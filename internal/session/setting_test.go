package session

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/db"
	"github.com/waltzofpearls/deepcove/internal/llmproxy"
	"github.com/waltzofpearls/deepcove/internal/sealed"
	"github.com/waltzofpearls/deepcove/internal/sharedlogin"
)

func asJSON(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func anotherSealKey(t *testing.T) *sealed.Key {
	t.Helper()
	key, err := sealed.NewKey(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// saveOneOfEachSecret stores every kind of secret a node keeps, each with "hunter2" in it.
func saveOneOfEachSecret(t *testing.T, database *sql.DB, sealKey *sealed.Key) {
	t.Helper()
	logins := NewSharedLoginStore(database, sealKey)
	failures := []error{
		NewAPIKeyStore(database, sealKey).setAPIKey("anthropic", "sk-ant-hunter2"),
		logins.Save("claude", sharedlogin.Login{AccessToken: "access-hunter2", RefreshToken: "refresh-hunter2"}),
		logins.SaveOtherAccounts("claude", sharedlogin.OtherAccounts{
			Waiting: &sharedlogin.WaitingLogin{Login: sharedlogin.Login{RefreshToken: "waiting-hunter2"}},
		}),
		StoreLLMProxy(database, sealKey, llmproxy.Proxy{
			URL: "http://proxy:9000", Headers: http.Header{"Authorization": {"Bearer hunter2"}},
		}),
	}
	for _, err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
}

var secretRows = []string{
	secretRow("api-key/anthropic"), secretRow("shared-login/claude"), secretRow("shared-login-others/claude"),
	secretRow(llmProxyHeadersKey),
}

// rowsInTheClear are the rows an earlier version kept the same secrets in.
var rowsInTheClear = []string{"api-key/anthropic", "shared-login/claude", "shared-login-others/claude", llmProxyHeadersKey}

func isSealedText(stored string) bool {
	return strings.HasPrefix(stored, "sealed:v1:") && !strings.Contains(stored, "hunter2")
}

func settingRows(t *testing.T, database *sql.DB) map[string]string {
	t.Helper()
	rows, err := database.Query(`SELECT key, value FROM settings`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	found := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		found[key] = value
	}
	return found
}

func TestSecrets_AreSealedInTheDatabase(t *testing.T) {
	database := db.OpenForTest(t)
	saveOneOfEachSecret(t, database, testSealKey(t))
	stored := settingRows(t, database)
	for _, key := range secretRows {
		if !isSealedText(stored[key]) {
			t.Errorf("%s is stored as %q, want it sealed", key, stored[key])
		}
	}
	// An earlier version reads these rows, and must find nothing it cannot read.
	for _, key := range rowsInTheClear {
		if value, found := stored[key]; found {
			t.Errorf("%s holds %q, want no such row", key, value)
		}
	}
	if stored["llm_proxy_url"] != "http://proxy:9000" {
		t.Errorf("the proxy URL is stored as %q, want it in the clear: it is no secret", stored["llm_proxy_url"])
	}
}

func TestSecrets_ReadAsNotSetUnderAnotherKey(t *testing.T) {
	database := db.OpenForTest(t)
	saveOneOfEachSecret(t, database, testSealKey(t))

	lostKey := anotherSealKey(t)
	if key, err := NewAPIKeyStore(database, lostKey).apiKey("anthropic"); key != "" || err != nil {
		t.Errorf("the API key = %q, %v; want none and no error", key, err)
	}
	logins := NewSharedLoginStore(database, lostKey)
	if _, found, err := logins.Load("claude"); found || err != nil {
		t.Errorf("the shared login was found: %v, %v; want none and no error", found, err)
	}
	if others, err := logins.LoadOtherAccounts("claude"); others.Waiting != nil || err != nil {
		t.Errorf("other accounts = %+v, %v; want none and no error", others, err)
	}
	proxy, err := LoadLLMProxy(database, lostKey)
	if err != nil || len(proxy.Headers) != 0 || proxy.URL != "http://proxy:9000" {
		t.Errorf("the proxy = %+v, %v; want its URL, no headers and no error", proxy, err)
	}
	// Saving again under the new key works, which is how the user recovers.
	if err := NewAPIKeyStore(database, lostKey).setAPIKey("anthropic", "sk-ant-again"); err != nil {
		t.Fatal(err)
	}
	if key, _ := NewAPIKeyStore(database, lostKey).apiKey("anthropic"); key != "sk-ant-again" {
		t.Errorf("the key saved again = %q, want it back", key)
	}
}

func TestAPIKeyStore_RemovingAKeyRemovesItsSealedRow(t *testing.T) {
	database := db.OpenForTest(t)
	store := NewAPIKeyStore(database, testSealKey(t))
	if err := store.setAPIKey("anthropic", "sk-ant-hunter2"); err != nil {
		t.Fatal(err)
	}
	if err := store.removeAPIKey("anthropic"); err != nil {
		t.Fatal(err)
	}
	if rows := settingRows(t, database); len(rows) != 0 {
		t.Errorf("settings after removing the key = %v, want nothing left", rows)
	}
}

func TestSealStoredSecrets(t *testing.T) {
	database := db.OpenForTest(t)
	sealKey := testSealKey(t)
	// What an earlier version left: every secret in the clear, beside settings that are no secret.
	earlier := map[string]string{
		"api-key/anthropic":          `"sk-ant-hunter2"`,
		"shared-login/claude":        asJSON(t, sharedlogin.Login{AccessToken: "access-hunter2", RefreshToken: "refresh-hunter2"}),
		"shared-login-others/claude": asJSON(t, sharedlogin.OtherAccounts{Kept: []string{"account-hunter2"}}),
		llmProxyHeadersKey:           `{"Authorization":"Bearer hunter2"}`,
		"llm_proxy_url":              "http://proxy:9000",
		"login-mode-default/claude":  `"api_key"`,
	}
	for key, value := range earlier {
		if err := saveSettingText(database, key, value); err != nil {
			t.Fatal(err)
		}
	}
	// A secret from another machine's key, as after restoring a database without its key file.
	foreign, _ := anotherSealKey(t).Seal(secretRow("api-key/openai"), `"sk-proj-foreign"`)
	if err := saveSettingText(database, secretRow("api-key/openai"), foreign); err != nil {
		t.Fatal(err)
	}

	// Twice, since every start runs it: the second finds nothing left to seal.
	for _, wantSealed := range []int{4, 0} {
		sealedNow, cannotOpen, err := SealStoredSecrets(database, sealKey)
		if err != nil || sealedNow != wantSealed || cannotOpen != 1 {
			t.Fatalf("SealStoredSecrets = %d sealed, %d it cannot open, %v; want %d and the one foreign secret",
				sealedNow, cannotOpen, err, wantSealed)
		}
	}
	stored := settingRows(t, database)
	for _, key := range secretRows {
		if !isSealedText(stored[key]) {
			t.Errorf("%s is stored as %q, want it sealed", key, stored[key])
		}
	}
	for _, key := range rowsInTheClear {
		if value, found := stored[key]; found {
			t.Errorf("%s still holds %q, want the row in the clear gone", key, value)
		}
	}
	for _, key := range []string{"llm_proxy_url", "login-mode-default/claude"} {
		if stored[key] != earlier[key] {
			t.Errorf("%s is stored as %q, want it left as %q", key, stored[key], earlier[key])
		}
	}
	if stored[secretRow("api-key/openai")] != foreign {
		t.Error("the foreign secret was changed, want it left for the day its key comes back")
	}
	// Everything an earlier version saved still reads back.
	if key, err := NewAPIKeyStore(database, sealKey).apiKey("anthropic"); key != "sk-ant-hunter2" || err != nil {
		t.Errorf("the API key = %q, %v; want the one saved before the upgrade", key, err)
	}
	logins := NewSharedLoginStore(database, sealKey)
	if login, found, err := logins.Load("claude"); !found || err != nil || login.RefreshToken != "refresh-hunter2" {
		t.Errorf("the shared login = %+v, %v, %v; want the one saved before the upgrade", login, found, err)
	}
	if others, err := logins.LoadOtherAccounts("claude"); err != nil || len(others.Kept) != 1 {
		t.Errorf("other accounts = %+v, %v; want the ones saved before the upgrade", others, err)
	}
	proxy, err := LoadLLMProxy(database, sealKey)
	if err != nil || proxy.Headers.Get("Authorization") != "Bearer hunter2" {
		t.Errorf("the proxy = %+v, %v; want the headers saved before the upgrade", proxy, err)
	}
}

func TestSealStoredSecrets_ARowInTheClearIsTheNewerOne(t *testing.T) {
	database := db.OpenForTest(t)
	sealKey := testSealKey(t)
	keys := NewAPIKeyStore(database, sealKey)
	if err := keys.setAPIKey("anthropic", "sk-ant-before-going-back"); err != nil {
		t.Fatal(err)
	}
	// The user went back to an earlier version, which saved a key its own way, and then came forward.
	if err := saveSettingText(database, "api-key/anthropic", `"sk-ant-saved-by-the-earlier-version"`); err != nil {
		t.Fatal(err)
	}
	if sealedNow, cannotOpen, err := SealStoredSecrets(database, sealKey); err != nil || sealedNow != 1 || cannotOpen != 0 {
		t.Fatalf("SealStoredSecrets = %d sealed, %d it cannot open, %v; want the one row sealed", sealedNow, cannotOpen, err)
	}
	if key, err := keys.apiKey("anthropic"); key != "sk-ant-saved-by-the-earlier-version" || err != nil {
		t.Errorf("the API key = %q, %v; want the one the earlier version saved last", key, err)
	}
}
