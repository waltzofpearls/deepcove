package session

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/llmproxy"
	"github.com/waltzofpearls/deepcove/internal/sharedlogin"
)

// staticProvider refreshes a login into itself. owners is which account each token belongs to.
type staticProvider struct{ owners map[string]string }

func (staticProvider) Refresh(_ context.Context, login sharedlogin.Login) (sharedlogin.Login, error) {
	return login, nil
}

func (p staticProvider) Account(_ context.Context, accessToken string) (sharedlogin.Account, error) {
	owner, ok := p.owners[accessToken]
	if !ok {
		return sharedlogin.Account{}, errors.New("the vendor does not know that token")
	}
	return sharedlogin.Account{ID: owner}, nil
}

func TestSharedLoginEndpoints(t *testing.T) {
	waiting := sharedlogin.OtherAccounts{Waiting: &sharedlogin.WaitingLogin{
		Login:     sharedlogin.Login{AccessToken: "b", RefreshToken: "s", AccountID: "account-2", AccountName: "work@example.com"},
		SandboxID: "machine-1",
	}}
	cases := []struct {
		name          string
		noKeeper      bool
		others        sharedlogin.OtherAccounts
		method        string
		path          string
		body          string
		wantStatus    int
		wantShared    string
		wantDefault   LoginMode
		wantHasKey    bool
		wantKeyEnding string
	}{
		{name: "status", method: http.MethodGet, path: "/api/shared-logins/claude", wantStatus: http.StatusOK, wantShared: "a", wantDefault: LoginShared},
		{name: "status of an agent that cannot share", method: http.MethodGet, path: "/api/shared-logins/codex", wantStatus: http.StatusNotFound, wantShared: "a"},
		{name: "status of Pi, which has a login per provider", method: http.MethodGet, path: "/api/shared-logins/pi", wantStatus: http.StatusOK, wantShared: "a", wantDefault: LoginShared},
		{name: "Pi's default can be changed", method: http.MethodPut, path: "/api/shared-logins/pi", body: `{"default_login_mode":"in_session"}`, wantStatus: http.StatusOK, wantShared: "a", wantDefault: LoginInSession},
		{name: "status on a node that shares nothing", noKeeper: true, method: http.MethodGet, path: "/api/shared-logins/claude", wantStatus: http.StatusNotFound, wantShared: "a"},
		{name: "switch", others: waiting, method: http.MethodPost, path: "/api/shared-logins/claude/switch", wantStatus: http.StatusOK, wantShared: "b"},
		{name: "keep", others: waiting, method: http.MethodPost, path: "/api/shared-logins/claude/keep", wantStatus: http.StatusOK, wantShared: "a"},
		{name: "switch with nothing waiting", method: http.MethodPost, path: "/api/shared-logins/claude/switch", wantStatus: http.StatusConflict, wantShared: "a"},
		{name: "change the default", method: http.MethodPut, path: "/api/shared-logins/claude", body: `{"default_login_mode":"in_session"}`, wantStatus: http.StatusOK, wantShared: "a", wantDefault: LoginInSession},
		{name: "a default the agent does not know", method: http.MethodPut, path: "/api/shared-logins/claude", body: `{"default_login_mode":"magic"}`, wantStatus: http.StatusBadRequest, wantShared: "a"},
		{name: "an earlier page saves an API key, only its ending comes back", method: http.MethodPut, path: "/api/shared-logins/claude", body: `{"api_key":" sk-ant-secret-wxyz "}`, wantStatus: http.StatusOK, wantShared: "a", wantDefault: LoginShared, wantHasKey: true, wantKeyEnding: "wxyz"},
		{name: "a key too short to show an ending is still saved", method: http.MethodPut, path: "/api/shared-logins/claude", body: `{"api_key":"abcd"}`, wantStatus: http.StatusOK, wantShared: "a", wantDefault: LoginShared, wantHasKey: true},
		{name: "settings of an agent that cannot share", method: http.MethodPut, path: "/api/shared-logins/codex", body: `{"default_login_mode":"in_session"}`, wantStatus: http.StatusNotFound, wantShared: "a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _, database := newTestService(t)
			store := NewSharedLoginStore(database, testSealKey(t))
			_ = store.Save("claude", sharedlogin.Login{AccessToken: "a", RefreshToken: "r", AccountID: "account-1"})
			_ = store.SaveOtherAccounts("claude", tc.others)
			if !tc.noKeeper {
				svc.SetSharedLogins(sharedlogin.NewKeeper(store, map[string]sharedlogin.Provider{
					"claude":          staticProvider{owners: map[string]string{"b": "account-2"}},
					"pi/openai-codex": staticProvider{},
				}), store)
			}
			keepAPIKey(t, svc, database, llmproxy.Anthropic, "")
			mux := http.NewServeMux()
			svc.AttachRoutes(mux)

			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if w.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d: %s", w.Code, tc.wantStatus, w.Body)
			}
			if shared, _, _ := store.Load("claude"); shared.AccessToken != tc.wantShared {
				t.Errorf("shared access token = %q, want %q", shared.AccessToken, tc.wantShared)
			}
			if tc.wantStatus == http.StatusOK && tc.method != http.MethodPost {
				var view sharedLoginView
				_ = json.Unmarshal(w.Body.Bytes(), &view)
				if view.DefaultLoginMode != tc.wantDefault || view.HasAPIKey != tc.wantHasKey || view.APIKeyEnding != tc.wantKeyEnding {
					t.Errorf("default %q has key %v ending %q, want %q %v %q",
						view.DefaultLoginMode, view.HasAPIKey, view.APIKeyEnding, tc.wantDefault, tc.wantHasKey, tc.wantKeyEnding)
				}
				if strings.Contains(w.Body.String(), "secret") {
					t.Error("the API key left the node")
				}
			}
		})
	}
}

func TestService_sharedLoginDetail(t *testing.T) {
	cases := []struct {
		name string
		// kept are the providers the node keeps a key for.
		kept []llmproxy.Provider
		// unreadable is a provider whose saved key cannot be read.
		unreadable *llmproxy.Provider
		noKeyStore bool
		agent      string
		isLoggedIn bool
		want       string
	}{
		{
			name: "keys and the account", kept: []llmproxy.Provider{llmproxy.Anthropic, llmproxy.OpenAI, llmproxy.Gemini}, agent: "pi", isLoggedIn: true,
			want: "Your API keys and ChatGPT sign in on this node. Ready now: Anthropic key, OpenAI API key, Gemini key, ChatGPT sign in.",
		},
		{
			name: "one key only", kept: []llmproxy.Provider{llmproxy.OpenAI}, agent: "pi",
			want: "Your API keys and ChatGPT sign in on this node. Ready now: OpenAI API key.",
		},
		{
			name: "the account only", agent: "pi", isLoggedIn: true,
			want: "Your API keys and ChatGPT sign in on this node. Ready now: ChatGPT sign in.",
		},
		{
			name: "nothing set up yet", agent: "pi",
			want: "Nothing is set up on this node yet. Add an API key in Settings, or run /login in the session to sign in to ChatGPT.",
		},
		{name: "an agent whose shared login is one account says nothing more", kept: []llmproxy.Provider{llmproxy.Anthropic}, agent: "claude", isLoggedIn: true},
		{name: "a node that keeps no keys says nothing more", noKeyStore: true, agent: "pi", isLoggedIn: true},
		{
			name: "a key that cannot be read does not hide what is ready", kept: []llmproxy.Provider{llmproxy.OpenAI},
			unreadable: &llmproxy.Anthropic, agent: "pi", isLoggedIn: true,
			want: "Your API keys and ChatGPT sign in on this node. Ready now: OpenAI API key, ChatGPT sign in.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _, database := newTestService(t)
			if !tc.noKeyStore {
				svc.SetAPIKeys(NewAPIKeyStore(database, testSealKey(t)))
			}
			for _, provider := range tc.kept {
				keepAPIKey(t, svc, database, provider, "a-key")
			}
			if tc.unreadable != nil {
				keepUnreadableAPIKey(t, database, *tc.unreadable)
			}
			got := svc.sharedLoginDetail(agents[tc.agent], sharedlogin.Status{LoggedIn: tc.isLoggedIn})
			if got != tc.want {
				t.Errorf("sharedLoginDetail = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestService_sharedLoginStatus(t *testing.T) {
	cases := []struct {
		name        string
		agent       string
		stored      map[string]sharedlogin.Login
		wantAccount string
		wantIn      bool
	}{
		{name: "nobody logged in to Pi", agent: "pi"},
		{
			name:  "Pi logged in to a provider",
			agent: "pi", stored: map[string]sharedlogin.Login{"pi/openai-codex": {AccessToken: "a", AccountName: "a@example.com"}},
			wantAccount: "a@example.com", wantIn: true,
		},
		{
			name:  "an agent with one login",
			agent: "claude", stored: map[string]sharedlogin.Login{"claude": {AccessToken: "a", AccountName: "c@example.com"}},
			wantAccount: "c@example.com", wantIn: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _, database := newTestService(t)
			store := NewSharedLoginStore(database, testSealKey(t))
			for key, login := range tc.stored {
				_ = store.Save(key, login)
			}
			svc.SetSharedLogins(sharedlogin.NewKeeper(store, map[string]sharedlogin.Provider{
				"claude": staticProvider{}, "pi/openai-codex": staticProvider{},
			}), store)
			got, err := svc.sharedLoginStatus(tc.agent)
			if err != nil || got.LoggedIn != tc.wantIn || got.Account != tc.wantAccount {
				t.Errorf("got %+v, %v; want logged in %v as %q", got, err, tc.wantIn, tc.wantAccount)
			}
		})
	}
}

func TestService_sharesLogin(t *testing.T) {
	cases := []struct {
		name        string
		defaultMode LoginMode
		mode        LoginMode
		want        bool
	}{
		{name: "shared", defaultMode: LoginInSession, mode: LoginShared, want: true},
		{name: "its own login", defaultMode: LoginShared, mode: LoginInSession, want: false},
		{name: "the API key", defaultMode: LoginShared, mode: LoginWithAPIKey, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			svc, _, _, database := newTestService(t)
			store := NewSharedLoginStore(database, testSealKey(t))
			_ = store.SetDefaultLoginMode("claude", tc.defaultMode)
			svc.SetSharedLogins(sharedlogin.NewKeeper(store, map[string]sharedlogin.Provider{"claude": staticProvider{}}), store)
			sess, err := svc.Create(ctx, CreateRequest{Agent: "claude"})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			_ = svc.repo.UpdateLoginMode(ctx, placeholderOwner, sess.ID, tc.mode, sess.UpdatedAt)

			if got, err := svc.sharesLogin("claude", sess.ID); err != nil || got != tc.want {
				t.Errorf("sharesLogin = %v, %v; want %v", got, err, tc.want)
			}
			if got, err := svc.sharesLogin("claude", workspaceVMHomeDiskID); err != nil || got != (tc.defaultMode == LoginShared) {
				t.Errorf("workspace VM sharesLogin = %v, %v; want it to follow the default %q", got, err, tc.defaultMode)
			}
		})
	}
}
