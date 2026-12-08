package sharedlogin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakePi stands in for Pi's command line: it renews the one login in configDir the way a vendor would,
// and counts how often it was asked.
type fakePi struct {
	runs    int
	err     error
	renewTo string
}

func (p *fakePi) run(_ context.Context, configDir string, args ...string) error {
	p.runs++
	if p.err != nil {
		return p.err
	}
	providerID := args[len(args)-1]
	path := filepath.Join(configDir, "auth.json")
	entry, err := readPiLoginEntry(path, providerID)
	if err != nil || entry == nil {
		return errors.New("pi found no login to renew")
	}
	if entry.Expires > time.Now().UnixMilli() {
		return errors.New("pi was handed a login that has not expired, so it would not ask the vendor")
	}
	access := p.renewTo
	if access == "" {
		access = entry.Access + "+"
	}
	renewed := piLoginEntry{Type: "oauth", Access: access, Refresh: entry.Refresh + "+", Expires: time.Now().Add(time.Hour).UnixMilli()}
	return writePiLoginEntry(path, providerID, &renewed)
}

// tokenOf builds an access token that names an account the way a vendor's does.
func tokenOf(claims map[string]any) string {
	payload, _ := json.Marshal(claims)
	return "header." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
}

func TestKeysFor(t *testing.T) {
	cases := []struct {
		agent string
		want  []string
	}{
		{agent: "claude", want: []string{"claude"}},
		{agent: "pi", want: []string{"pi/openai-codex"}},
	}
	for _, tc := range cases {
		t.Run(tc.agent, func(t *testing.T) {
			got := KeysFor(tc.agent)
			if !slices.Equal(got, tc.want) {
				t.Errorf("KeysFor = %v, want %v", got, tc.want)
			}
			for _, key := range got {
				if AgentOf(key) != tc.agent {
					t.Errorf("AgentOf(%q) = %q, want %q", key, AgentOf(key), tc.agent)
				}
			}
		})
	}
}

func TestPiProvider_Refresh(t *testing.T) {
	cases := []struct {
		name string
		pi   fakePi
		// again asks a second time with what the first returned, with this refresh token when one is set.
		again             bool
		againRefreshToken string
		wantAccess        string
		wantRuns          int
		wantErr           bool
	}{
		{name: "pi renews the login", wantAccess: "a+", wantRuns: 1},
		{name: "pi fails", pi: fakePi{err: errors.New("no network")}, wantRuns: 1, wantErr: true},
		{name: "pi hands back the same token", pi: fakePi{renewTo: "a"}, wantRuns: 1, wantErr: true},
		{
			name:  "a login this host just got from the vendor is not renewed again",
			again: true, wantAccess: "a+", wantRuns: 1,
		},
		{
			name:  "the host's token with a refresh token a session made up is renewed",
			again: true, againRefreshToken: "made-up", wantAccess: "a++", wantRuns: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pi := tc.pi
			provider := &piProvider{providerID: "openai-codex", runPi: pi.run}
			got, err := provider.Refresh(context.Background(), Login{AccessToken: "a", RefreshToken: "r"})
			if tc.again && err == nil {
				if tc.againRefreshToken != "" {
					got.RefreshToken = tc.againRefreshToken
				}
				got, err = provider.Refresh(context.Background(), got)
			}
			if (err != nil) != tc.wantErr || got.AccessToken != tc.wantAccess || pi.runs != tc.wantRuns {
				t.Fatalf("got %q after %d runs, %v; want %q after %d runs, an error: %v",
					got.AccessToken, pi.runs, err, tc.wantAccess, tc.wantRuns, tc.wantErr)
			}
			if err == nil && time.Until(got.ExpiresAt) < 30*time.Minute {
				t.Errorf("expires at %s, want the time pi wrote", got.ExpiresAt)
			}
		})
	}
}

func TestPiProvider_Account(t *testing.T) {
	cases := []struct {
		name  string
		token string
		want  Account
	}{
		{name: "an email in the token", token: tokenOf(map[string]any{"sub": "user-1", "email": "a@example.com"}), want: Account{ID: "user-1", Name: "a@example.com"}},
		{
			name:  "an email in OpenAI's profile",
			token: tokenOf(map[string]any{"sub": "user-1", "https://api.openai.com/profile": map[string]any{"email": "b@example.com"}}),
			want:  Account{ID: "user-1", Name: "b@example.com"},
		},
		{name: "a token that names no account", token: "opaque-token", want: Account{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := (&piProvider{}).Account(context.Background(), tc.token)
			if err != nil || got != tc.want {
				t.Errorf("Account = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestPiLoginFiles(t *testing.T) {
	const others = `"google":{"type":"api_key","key":"gemini-key"},"xai":{"type":"oauth","access":"x","refresh":"y","expires":1}`
	cases := []struct {
		name        string
		before      string
		write       *Login
		remove      bool
		wantRead    Login
		wantInFile  []string
		wantMissing string
	}{
		{name: "no file", wantRead: Login{}},
		{
			name:     "a login the session made itself",
			before:   `{"openai-codex":{"type":"oauth","access":"a","refresh":"r","expires":2000},` + others + `}`,
			wantRead: Login{AccessToken: "a", RefreshToken: "r", ExpiresAt: time.UnixMilli(2000)},
		},
		{
			name:     "a copy the host handed out has no refresh token to offer",
			before:   `{"openai-codex":{"type":"oauth","access":"a","refresh":"` + piHostRefreshes + `","expires":2000}}`,
			wantRead: Login{AccessToken: "a", ExpiresAt: time.UnixMilli(2000)},
		},
		{name: "an API key is not a login to share", before: `{"openai-codex":{"type":"api_key","key":"k"}}`, wantRead: Login{}},
		{
			name:       "writing keeps every other provider",
			before:     `{` + others + `}`,
			write:      &Login{AccessToken: "new", ExpiresAt: time.UnixMilli(3000)},
			wantRead:   Login{AccessToken: "new", ExpiresAt: time.UnixMilli(3000)},
			wantInFile: []string{`"gemini-key"`, `"refresh":"y"`, `"refresh":"` + piHostRefreshes + `"`},
		},
		{
			name:        "removing logs out of this provider only",
			before:      `{"openai-codex":{"type":"oauth","access":"a","refresh":"r","expires":2000},` + others + `}`,
			remove:      true,
			wantRead:    Login{},
			wantInFile:  []string{`"gemini-key"`, `"refresh":"y"`},
			wantMissing: "openai-codex",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := piLoginFiles{home: t.TempDir(), providerID: "openai-codex"}
			if tc.before != "" {
				if err := writeFileAtomic(files.TokenPath(), []byte(tc.before)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.write != nil {
				if err := files.WriteTokens(*tc.write); err != nil {
					t.Fatalf("WriteTokens: %v", err)
				}
			}
			if tc.remove {
				if err := files.RemoveTokens(); err != nil {
					t.Fatalf("RemoveTokens: %v", err)
				}
			}
			got, onboarded, err := files.Read()
			if err != nil || !onboarded || got.AccessToken != tc.wantRead.AccessToken ||
				got.RefreshToken != tc.wantRead.RefreshToken || !got.ExpiresAt.Equal(tc.wantRead.ExpiresAt) {
				t.Errorf("Read = %+v, %v, %v; want %+v", got, onboarded, err, tc.wantRead)
			}
			body, _ := os.ReadFile(files.TokenPath())
			for _, want := range tc.wantInFile {
				if !strings.Contains(string(body), want) {
					t.Errorf("auth.json lost %s: %s", want, body)
				}
			}
			if tc.wantMissing != "" && strings.Contains(string(body), tc.wantMissing) {
				t.Errorf("auth.json still has %s: %s", tc.wantMissing, body)
			}
		})
	}
}

func TestKeeper_Offer_PiLoginThatNamesNoAccountWaitsForTheUser(t *testing.T) {
	store := newMemoryStore()
	pi := fakePi{}
	keeper := NewKeeper(store, map[string]Provider{"pi/openai-codex": &piProvider{providerID: "openai-codex", runPi: pi.run}})
	ctx := context.Background()
	first := Login{AccessToken: "first", RefreshToken: "r1", ExpiresAt: time.Now().Add(time.Hour)}
	if err := keeper.Offer(ctx, "pi/openai-codex", "machine-1", first); err != nil {
		t.Fatalf("the first login: %v", err)
	}
	second := Login{AccessToken: "second", RefreshToken: "r2", ExpiresAt: time.Now().Add(2 * time.Hour)}
	if err := keeper.Offer(ctx, "pi/openai-codex", "machine-2", second); !errors.Is(err, ErrDifferentAccount) {
		t.Fatalf("the second login: err = %v, want it to wait for the user", err)
	}
	if got, _, _ := store.Load("pi/openai-codex"); got.AccessToken != "first+" {
		t.Errorf("shared access token = %q, want the first login, renewed", got.AccessToken)
	}
	if others, _ := store.LoadOtherAccounts("pi/openai-codex"); others.Waiting == nil || others.Waiting.Login.AccessToken != "second" {
		t.Errorf("waiting = %+v, want the second login", others.Waiting)
	}
	session, err := keeper.ForSession(ctx, "pi/openai-codex")
	if err != nil || session.RefreshToken != "" || session.AccessToken != "first+" {
		t.Errorf("a session gets %+v, %v; want the first login with no refresh token", session, err)
	}
}
