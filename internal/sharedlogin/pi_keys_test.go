package sharedlogin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPiKeyProvider_Account(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		wantName string
		wantErr  bool
	}{
		{name: "a key is named by its ending", key: "sk-ant-api03-secret-4f2a", wantName: "Anthropic API key ending 4f2a"},
		{name: "a short key shows none of itself", key: "short", wantName: "Anthropic API key"},
		{name: "the stand-in a session holds is not a key", key: piSessionKey, wantErr: true},
		{name: "nothing is not a key", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := piKeyProvider{name: "Anthropic"}.Account(context.Background(), tc.key)
			if (err != nil) != tc.wantErr || got.Name != tc.wantName {
				t.Errorf("Account = %+v, %v; want the name %q, an error: %v", got, err, tc.wantName, tc.wantErr)
			}
			if err == nil && (got.ID == "" || strings.Contains(got.ID, tc.key)) {
				t.Errorf("the account id %q must be set and must not hold the key", got.ID)
			}
		})
	}
}

func TestPiKeyFiles(t *testing.T) {
	const others = `"openai-codex":{"type":"oauth","access":"a","refresh":"r","expires":1}`
	cases := []struct {
		name string
		// before is auth.json before, empty for no file.
		before string
		// elsewhere leaves the provider's requests going where Pi sends them, not to the host.
		elsewhere bool
		// models is a models file the user wrote before the host's addresses were added.
		models string
		// write is the key to write, remove removes it, and neither only reads.
		write      string
		remove     bool
		wantRead   Login
		wantEntry  string
		wantOthers bool
		// wantCleared reads, and wants the entry gone from the file afterwards.
		wantCleared bool
	}{
		{name: "no file"},
		{
			name:     "a key the user typed is a login to offer the host",
			before:   `{"anthropic":{"type":"api_key","key":"typed-key"}}`,
			wantRead: Login{AccessToken: "typed-key", RefreshToken: piKeyOffered, AccountID: piKeyFingerprint("typed-key")},
		},
		{
			name:     "the stand-in the host handed out is nothing to offer",
			before:   `{"anthropic":{"type":"api_key","key":"$DEEPCOVE_LLM_TOKEN"}}`,
			wantRead: Login{AccessToken: piSessionKey},
		},
		{name: "an account sign in is not a key", before: `{"anthropic":{"type":"oauth","access":"a","refresh":"r","expires":1}}`},
		{name: "a key written as a variable's name is not offered", before: `{"anthropic":{"type":"api_key","key":"$ANTHROPIC_API_KEY"}}`},
		{name: "a key Pi gets by running a command is not offered", before: `{"anthropic":{"type":"api_key","key":"!op read op://keys/anthropic"}}`},
		{name: "a key with a variable inside it is not offered", before: `{"anthropic":{"type":"api_key","key":"sk-${TEAM}-key"}}`},
		{
			name:   "a key of a provider whose requests do not go to the host is not offered",
			before: `{"anthropic":{"type":"api_key","key":"typed-key"}}`, elsewhere: true,
		},
		{
			name:   "and is not written over",
			before: `{"anthropic":{"type":"api_key","key":"typed-key"}}`, elsewhere: true, write: piSessionKey,
			wantEntry: `{"type":"api_key","key":"typed-key"}`,
		},
		{name: "with no login yet, the stand-in is not written for a provider sent elsewhere", elsewhere: true, write: piSessionKey},
		{
			name:   "a key of a provider with a model the user sent elsewhere is not offered",
			before: `{"anthropic":{"type":"api_key","key":"typed-key"}}`,
			models: `{"providers":{"anthropic":{"models":[{"id":"own-model","baseUrl":"https://gateway.example"}]}}}`,
		},
		{
			name:   "nor is it when the user adds that model after the host's address was set",
			before: `{"anthropic":{"type":"api_key","key":"typed-key"}}`,
			models: `{"providers":{"anthropic":{"baseUrl":"http://127.0.0.1:9100/pi/anthropic","models":[{"id":"own-model","baseUrl":"https://gateway.example"}]}}}`,
		},
		{
			name:   "a key written as a variable's name is not written over",
			before: `{"anthropic":{"type":"api_key","key":"$ANTHROPIC_API_KEY"}}`, write: piSessionKey,
			wantEntry: `{"type":"api_key","key":"$ANTHROPIC_API_KEY"}`,
		},
		{
			name:   "writing the stand-in keeps every other provider",
			before: `{"anthropic":{"type":"api_key","key":"typed-key"},` + others + `}`, write: piSessionKey,
			wantEntry: `{"type":"api_key","key":"$DEEPCOVE_LLM_TOKEN"}`, wantOthers: true,
		},
		{
			name:   "an account sign in the user made is not written over",
			before: `{"anthropic":{"type":"oauth","access":"a","refresh":"r","expires":1}}`, write: piSessionKey,
			wantEntry: `{"type":"oauth","access":"a","refresh":"r","expires":1}`,
		},
		{
			name:   "removing takes only this provider's key",
			before: `{"anthropic":{"type":"api_key","key":"$DEEPCOVE_LLM_TOKEN"},` + others + `}`, remove: true,
			wantOthers: true,
		},
		{
			name:   "a key typed while the host was asked, another one than the host keeps, is not written over",
			before: `{"anthropic":{"type":"api_key","key":"typed-a-moment-ago"}}`, write: piSessionKey,
			wantEntry: `{"type":"api_key","key":"typed-a-moment-ago"}`,
		},
		{
			name:   "removing leaves a key typed while the host was asked",
			before: `{"anthropic":{"type":"api_key","key":"typed-a-moment-ago"}}`, remove: true,
			wantEntry: `{"type":"api_key","key":"typed-a-moment-ago"}`,
		},
		{
			name:   "a stand-in is cleared once the user sends the provider elsewhere",
			before: `{"anthropic":{"type":"api_key","key":"$DEEPCOVE_LLM_TOKEN"},` + others + `}`, elsewhere: true,
			wantOthers: true, wantCleared: true,
		},
		{
			name:   "and once the user gives one of its models an address of its own",
			before: `{"anthropic":{"type":"api_key","key":"$DEEPCOVE_LLM_TOKEN"}}`, wantCleared: true,
			models: `{"providers":{"anthropic":{"baseUrl":"http://127.0.0.1:9100/pi/anthropic","models":[{"id":"own-model","baseUrl":"https://gateway.example"}]}}}`,
		},
		{
			name:   "removing leaves an account sign in",
			before: `{"anthropic":{"type":"oauth","access":"a","refresh":"r","expires":1}}`, remove: true,
			wantEntry: `{"type":"oauth","access":"a","refresh":"r","expires":1}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			files := LoginFilesFor("pi/anthropic", home)
			if tc.models != "" {
				_ = os.MkdirAll(filepath.Dir(piModelsPath(home)), 0o700)
				if err := os.WriteFile(piModelsPath(home), []byte(tc.models), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.elsewhere {
				if err := PointPiAtHost(home); err != nil {
					t.Fatal(err)
				}
			}
			if tc.before != "" {
				if err := os.MkdirAll(filepath.Dir(files.TokenPath()), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(files.TokenPath(), []byte(tc.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch {
			case tc.remove:
				if err := files.RemoveTokens(); err != nil {
					t.Fatalf("RemoveTokens: %v", err)
				}
			case tc.write != "":
				// The host keeps "typed-key", and says so by its fingerprint.
				if err := files.WriteTokens(Login{AccessToken: tc.write, AccountID: piKeyFingerprint("typed-key")}); err != nil {
					t.Fatalf("WriteTokens: %v", err)
				}
			default:
				got, _, err := files.Read()
				if err != nil || got.AccessToken != tc.wantRead.AccessToken || got.RefreshToken != tc.wantRead.RefreshToken ||
					got.AccountID != tc.wantRead.AccountID {
					t.Errorf("Read = %+v, %v; want %+v", got, err, tc.wantRead)
				}
				if !tc.wantCleared {
					return
				}
			}
			var entries map[string]json.RawMessage
			if body, err := os.ReadFile(files.TokenPath()); err == nil {
				if err := json.Unmarshal(body, &entries); err != nil {
					t.Fatalf("auth.json = %q: %v", body, err)
				}
			}
			if got := string(entries["anthropic"]); got != tc.wantEntry {
				t.Errorf("the anthropic entry = %s, want %s", got, tc.wantEntry)
			}
			if _, kept := entries["openai-codex"]; kept != tc.wantOthers {
				t.Errorf("the other provider's entry kept: %v, want %v", kept, tc.wantOthers)
			}
		})
	}
}

func TestGuestSync_PiAPIKey(t *testing.T) {
	store := newMemoryStore()
	keeper := NewKeeper(store, Providers(nil, nil))
	// Two sessions on two machines, each with a home of its own, asking the same host.
	session := func(sandboxID string) (*GuestSync, string) {
		home := t.TempDir()
		if err := PointPiAtHost(home); err != nil {
			t.Fatal(err)
		}
		ask := func(request Request) (Reply, error) {
			return keeper.answer(context.Background(), request.Agent, "session", sandboxID, request), nil
		}
		return &GuestSync{Agent: "pi/anthropic", Files: LoginFilesFor("pi/anthropic", home), Ask: ask}, home
	}
	typeKey := func(home, key string) {
		path := filepath.Join(home, ".pi", "agent", "auth.json")
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, []byte(`{"anthropic":{"type":"api_key","key":"`+key+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	heldIn := func(home string) string {
		body, _ := os.ReadFile(filepath.Join(home, ".pi", "agent", "auth.json"))
		var entries map[string]piKeyEntry
		_ = json.Unmarshal(body, &entries)
		return entries["anthropic"].Key
	}
	first, firstHome := session("machine-1")
	second, secondHome := session("machine-2")

	if err := second.Once(); err != nil || heldIn(secondHome) != "" {
		t.Fatalf("with no key kept, a session holds %q, %v; want nothing", heldIn(secondHome), err)
	}
	typeKey(firstHome, "sk-ant-first-key-4f2a")
	for _, sync := range []*GuestSync{first, second} {
		if err := sync.Once(); err != nil {
			t.Fatalf("Once: %v", err)
		}
	}
	if kept, err := keeper.PiAPIKey("anthropic"); err != nil || kept != "sk-ant-first-key-4f2a" {
		t.Errorf("the host keeps %q, %v; want the key the user typed", kept, err)
	}
	for name, home := range map[string]string{"the session the key was typed in": firstHome, "another session": secondHome} {
		if held := heldIn(home); held != piSessionKey {
			t.Errorf("%s holds %q, want only the stand-in", name, held)
		}
	}
	if status, _ := keeper.Status("pi/anthropic"); status.Account != "Anthropic API key ending 4f2a" {
		t.Errorf("the user is shown %q", status.Account)
	}

	// Another key for the same provider waits for the user, and its session keeps using it meanwhile.
	typeKey(secondHome, "sk-ant-other-key-9z9z")
	if err := second.Once(); err != nil {
		t.Fatalf("Once: %v", err)
	}
	status, _ := keeper.Status("pi/anthropic")
	if status.Waiting == nil || status.Waiting.Account != "Anthropic API key ending 9z9z" || status.Waiting.SandboxID != "machine-2" {
		t.Errorf("waiting = %+v, want the second key, from its machine", status.Waiting)
	}
	if kept, _ := keeper.PiAPIKey("anthropic"); kept != "sk-ant-first-key-4f2a" || heldIn(secondHome) != "sk-ant-other-key-9z9z" {
		t.Errorf("before the user chooses: the host keeps %q and the session holds %q", kept, heldIn(secondHome))
	}
	if err := keeper.SwitchToWaitingLogin(context.Background(), "pi/anthropic"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	_ = second.Once()
	if kept, _ := keeper.PiAPIKey("anthropic"); kept != "sk-ant-other-key-9z9z" || heldIn(secondHome) != piSessionKey {
		t.Errorf("after Switch: the host keeps %q and the session holds %q", kept, heldIn(secondHome))
	}
}

func TestKeeper_PiAPIKey(t *testing.T) {
	store := newMemoryStore()
	_ = store.Save("pi/openai-codex", Login{AccessToken: "an-account-sign-in"})
	keeper := NewKeeper(store, Providers(nil, nil))
	cases := []struct {
		name     string
		provider string
		wantErr  bool
	}{
		{name: "no key kept yet", provider: "anthropic"},
		{name: "an account sign in is never handed out as a key", provider: "openai-codex", wantErr: true},
		{name: "a provider nobody listed", provider: "elsewhere", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := keeper.PiAPIKey(tc.provider)
			if (err != nil) != tc.wantErr || got != "" {
				t.Errorf("PiAPIKey = %q, %v; want nothing, an error: %v", got, err, tc.wantErr)
			}
		})
	}
	if _, err := keeper.ForSession(context.Background(), "pi/anthropic"); !errors.Is(err, ErrNoLogin) {
		t.Errorf("ForSession with no key kept: %v", err)
	}
}

func TestPointPiAtHost(t *testing.T) {
	cases := []struct {
		name string
		// before is models.json before, empty for no file.
		before string
		// wantKept is what must still be in the file as the user wrote it.
		wantKept []string
		// wantOwnAddress is the address Anthropic must end with, when not the host's. "none" is no address.
		wantOwnAddress string
		wantErr        bool
		wantUnchanged  bool
	}{
		{name: "no file"},
		{
			name:     "a provider the user added stays",
			before:   `{"providers":{"ollama":{"baseUrl":"http://localhost:11434/v1","models":[{"id":"llama3"}]}}}`,
			wantKept: []string{`"ollama": {`, `"baseUrl": "http://localhost:11434/v1"`, `"id": "llama3"`},
		},
		{
			name:     "what the user set on a listed provider stays",
			before:   `{"providers":{"anthropic":{"headers":{"x-team":"a"}}}}`,
			wantKept: []string{`"x-team": "a"`},
		},
		{
			name:           "a listed provider the user gave an address of their own keeps it",
			before:         `{"providers":{"anthropic":{"baseUrl":"https://gateway.example","apiKey":"gw-key"}}}`,
			wantKept:       []string{`"apiKey": "gw-key"`},
			wantOwnAddress: "https://gateway.example",
		},
		{
			name:           "a listed provider with a model the user sent elsewhere is not pointed at the host",
			before:         `{"providers":{"anthropic":{"models":[{"id":"own-model","baseUrl":"https://gateway.example"}]}}}`,
			wantKept:       []string{`"baseUrl": "https://gateway.example"`},
			wantOwnAddress: "none",
		},
		{name: "a file already pointing at the host is not written again", wantUnchanged: true},
		{name: "a file that does not parse is left as it is", before: `{"providers": {`, wantErr: true, wantUnchanged: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := piModelsPath(home)
			if tc.before != "" {
				_ = os.MkdirAll(filepath.Dir(path), 0o700)
				if err := os.WriteFile(path, []byte(tc.before), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if tc.wantUnchanged {
				if err := PointPiAtHost(home); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.Stat(path)
			err := PointPiAtHost(home)
			if (err != nil) != tc.wantErr {
				t.Fatalf("PointPiAtHost: %v, want an error: %v", err, tc.wantErr)
			}
			after, _ := os.Stat(path)
			if tc.wantUnchanged {
				if !os.SameFile(before, after) {
					t.Errorf("the file was written again")
				}
				return
			}
			body, _ := os.ReadFile(path)
			var models struct {
				Providers map[string]struct {
					BaseURL string `json:"baseUrl"`
				} `json:"providers"`
			}
			if err := json.Unmarshal(body, &models); err != nil {
				t.Fatalf("models.json = %q: %v", body, err)
			}
			for _, provider := range piKeyProviders {
				want := "http://127.0.0.1:9100/pi/" + provider.ID
				if provider.ID == "anthropic" && tc.wantOwnAddress != "" {
					want = strings.TrimPrefix(tc.wantOwnAddress, "none")
				}
				if got := models.Providers[provider.ID].BaseURL; got != want {
					t.Errorf("%s is sent to %q, want %q", provider.ID, got, want)
				}
			}
			for _, kept := range tc.wantKept {
				if !strings.Contains(string(body), kept) {
					t.Errorf("models.json lost %s:\n%s", kept, body)
				}
			}
		})
	}
}

// blockedProvider never finishes a refresh until released, as a vendor that stopped answering.
type blockedProvider struct {
	started, release chan struct{}
}

func (p blockedProvider) Refresh(context.Context, Login) (Login, error) {
	close(p.started)
	<-p.release
	return Login{}, errors.New("released")
}

func (blockedProvider) Account(context.Context, string) (Account, error) { return Account{}, nil }

func TestKeeper_PiAPIKey_DoesNotWaitForAnotherProvidersRefresh(t *testing.T) {
	store := newMemoryStore()
	_ = store.Save("pi/openai-codex", Login{AccessToken: "about-to-expire", RefreshToken: "r"})
	_ = store.Save("pi/anthropic", Login{AccessToken: "sk-ant-kept"})
	providers := Providers(nil, nil)
	stuck := blockedProvider{started: make(chan struct{}), release: make(chan struct{})}
	providers["pi/openai-codex"] = stuck
	keeper := NewKeeper(store, providers)
	go func() { _, _ = keeper.ForSession(context.Background(), "pi/openai-codex") }()
	<-stuck.started
	defer close(stuck.release)

	got := make(chan string, 1)
	go func() {
		key, _ := keeper.PiAPIKey("anthropic")
		got <- key
	}()
	select {
	case key := <-got:
		if key != "sk-ant-kept" {
			t.Errorf("PiAPIKey = %q", key)
		}
	case <-time.After(2 * time.Second):
		t.Error("the key waited for another provider's refresh")
	}
}
