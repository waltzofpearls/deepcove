package session

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/llmproxy"
)

// keepAPIKey has svc keep key for provider, and no key for it when key is empty.
func keepAPIKey(t *testing.T, svc *Service, database *sql.DB, provider llmproxy.Provider, key string) {
	t.Helper()
	store := NewAPIKeyStore(database, testSealKey(t))
	svc.SetAPIKeys(store)
	err := store.removeAPIKey(provider.ID)
	if key != "" {
		err = store.setAPIKey(provider.ID, key)
	}
	if err != nil {
		t.Fatalf("keep the %s key: %v", provider.Name, err)
	}
}

// keepUnreadableAPIKey saves a row for provider that opens with the node's key but does not hold a key.
func keepUnreadableAPIKey(t *testing.T, database *sql.DB, provider llmproxy.Provider) {
	t.Helper()
	row := secretRow(apiKeyKey(provider.ID))
	stored, err := testSealKey(t).Seal(row, "not a saved key")
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSettingText(database, row, stored); err != nil {
		t.Fatal(err)
	}
}

func TestService_APIKeyHandlers(t *testing.T) {
	anthropic := apiKeyView{Provider: "anthropic", Name: "Anthropic", KeyExample: "sk-ant-…", UsedBy: []string{"Claude Code", "Pi"}, ReadAtStart: []string{"Pi"}}
	openAI := apiKeyView{Provider: "openai", Name: "OpenAI API", KeyExample: "sk-proj-…", UsedBy: []string{"Codex", "Pi"}, ReadAtStart: []string{"Pi"}}
	gemini := apiKeyView{Provider: "gemini", Name: "Gemini", KeyExample: "AIza… or AQ.…", UsedBy: []string{"Pi"}, ReadAtStart: []string{"Pi"}}
	withKey := func(view apiKeyView, ending string) apiKeyView {
		view.HasKey, view.KeyEnding = true, ending
		return view
	}
	cases := []struct {
		name string
		// saved is the Anthropic key the node holds before the request, empty for none.
		saved      string
		noStore    bool
		method     string
		path       string
		body       string
		wantStatus int
		want       []apiKeyView
	}{
		{name: "no keys yet", method: http.MethodGet, path: "/api/api-keys", wantStatus: http.StatusOK, want: []apiKeyView{anthropic, openAI, gemini}},
		{name: "one key saved, only its ending comes back", saved: "sk-ant-secret-wxyz", method: http.MethodGet, path: "/api/api-keys", wantStatus: http.StatusOK, want: []apiKeyView{withKey(anthropic, "wxyz"), openAI, gemini}},
		{name: "add a key", method: http.MethodPut, path: "/api/api-keys/openai", body: `{"key":" sk-proj-secret-abcd "}`, wantStatus: http.StatusOK, want: []apiKeyView{anthropic, withKey(openAI, "abcd"), gemini}},
		{name: "add a Gemini key", method: http.MethodPut, path: "/api/api-keys/gemini", body: `{"key":"AQ.made-up-wxyz"}`, wantStatus: http.StatusOK, want: []apiKeyView{anthropic, openAI, withKey(gemini, "wxyz")}},
		{name: "change a key", saved: "sk-ant-secret-wxyz", method: http.MethodPut, path: "/api/api-keys/anthropic", body: `{"key":"sk-ant-secret-1234"}`, wantStatus: http.StatusOK, want: []apiKeyView{withKey(anthropic, "1234"), openAI, gemini}},
		{name: "a key too short to show an ending is still saved", method: http.MethodPut, path: "/api/api-keys/anthropic", body: `{"key":"abcd"}`, wantStatus: http.StatusOK, want: []apiKeyView{withKey(anthropic, ""), openAI, gemini}},
		{name: "an empty key is refused", saved: "sk-ant-secret-wxyz", method: http.MethodPut, path: "/api/api-keys/anthropic", body: `{"key":"  "}`, wantStatus: http.StatusBadRequest},
		{name: "a body that is not JSON is refused", method: http.MethodPut, path: "/api/api-keys/anthropic", body: `sk-ant`, wantStatus: http.StatusBadRequest},
		{name: "remove a key", saved: "sk-ant-secret-wxyz", method: http.MethodDelete, path: "/api/api-keys/anthropic", wantStatus: http.StatusOK, want: []apiKeyView{anthropic, openAI, gemini}},
		{name: "remove a key that is not there", method: http.MethodDelete, path: "/api/api-keys/anthropic", wantStatus: http.StatusOK, want: []apiKeyView{anthropic, openAI, gemini}},
		{name: "a provider deepcove does not know", method: http.MethodPut, path: "/api/api-keys/magic", body: `{"key":"abc"}`, wantStatus: http.StatusNotFound},
		{name: "an agent's name is not a provider", method: http.MethodPut, path: "/api/api-keys/claude", body: `{"key":"abc"}`, wantStatus: http.StatusNotFound},
		{name: "a node that keeps no keys", noStore: true, method: http.MethodGet, path: "/api/api-keys", wantStatus: http.StatusNotFound},
		{name: "saving on a node that keeps no keys", noStore: true, method: http.MethodPut, path: "/api/api-keys/anthropic", body: `{"key":"abc"}`, wantStatus: http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _, database := newTestService(t)
			if !tc.noStore {
				keepAPIKey(t, svc, database, llmproxy.Anthropic, tc.saved)
			}
			mux := http.NewServeMux()
			svc.AttachRoutes(mux)

			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantStatus, w.Body)
			}
			if strings.Contains(w.Body.String(), "secret") {
				t.Error("the API key left the node")
			}
			if tc.wantStatus != http.StatusOK {
				if tc.saved != "" {
					if key, _ := svc.apiKeys.apiKey("anthropic"); key != tc.saved {
						t.Errorf("a refused request left the key as %q, want %q", key, tc.saved)
					}
				}
				return
			}
			var got []apiKeyView
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("answer = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}
