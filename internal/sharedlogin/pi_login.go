package sharedlogin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Pi logs in to model providers, each with a login of its own. Each one Pi shares is kept under its own
// key, so the keeper holds one login per provider, as it holds one per agent.
const piKeyPrefix = "pi/"

// piSharedProviders are the Pi providers whose account sign in the host keeps and renews. One is added
// only after its vendor's terms and a real login have been checked.
var piSharedProviders = []string{"openai-codex"}

// KeysFor lists the keys an agent's shared logins are kept under: its own name, or one per provider
// for Pi, whether the host keeps that provider's account sign in or its API key.
func KeysFor(agent string) []string {
	if agent != "pi" {
		return []string{agent}
	}
	keys := make([]string, 0, len(piSharedProviders)+len(piKeyProviders))
	for _, provider := range piSharedProviders {
		keys = append(keys, piKeyPrefix+provider)
	}
	for _, provider := range piKeyProviders {
		keys = append(keys, piKeyPrefix+provider.ID)
	}
	return keys
}

// AgentOf is the agent a key belongs to.
func AgentOf(key string) string {
	if strings.HasPrefix(key, piKeyPrefix) {
		return "pi"
	}
	return key
}

// piRefreshWindow is how long before expiry the host renews a login it issued itself. Shorter than the
// keeper's window, since some providers' logins last less than that.
const piRefreshWindow = 10 * time.Minute

// piProvider renews one Pi provider's login by running Pi itself on the host, so the host needs no
// code for each vendor.
type piProvider struct {
	// providerID is Pi's name for the provider, such as openai-codex.
	providerID string
	// runPi runs Pi's command line on this node with configDir as its config folder.
	runPi func(ctx context.Context, configDir string, args ...string) error
	// account asks whose login an access token is, in a way a session cannot fake. Each provider needs
	// its own, since the host takes the token from a session.
	account func(ctx context.Context, accessToken string) (Account, error)

	mu sync.Mutex
	// issued is each login this host got from the vendor, by access token.
	issued map[string]Login
}

// Refresh trades the refresh token for a new login. A login the host itself got from the vendor is
// returned as the vendor gave it until it nears expiry, since the keeper asks earlier than a short lived
// login allows.
func (p *piProvider) Refresh(ctx context.Context, login Login) (Login, error) {
	p.mu.Lock()
	issued, isIssuedHere := p.issued[login.AccessToken]
	p.mu.Unlock()
	// Only with the refresh token the vendor gave, or a session could have a made up one saved.
	if isIssuedHere && issued.RefreshToken == login.RefreshToken && time.Until(issued.ExpiresAt) > piRefreshWindow {
		return issued, nil
	}
	configDir, err := os.MkdirTemp("", "deepcove-pi-login-*")
	if err != nil {
		return Login{}, err
	}
	defer func() { _ = os.RemoveAll(configDir) }()
	authPath := filepath.Join(configDir, "auth.json")
	// Written as already expired, so Pi asks the vendor rather than reuse what a session offered.
	expired := piLoginEntry{Type: "oauth", Access: login.AccessToken, Refresh: login.RefreshToken}
	if err := writePiLoginEntry(authPath, p.providerID, expired); err != nil {
		return Login{}, err
	}
	if err := p.runPi(ctx, configDir, "auth", "print-bearer-token", "--provider", p.providerID); err != nil {
		return Login{}, fmt.Errorf("sharedlogin: pi could not renew the %s login: %w", p.providerID, err)
	}
	renewed, err := readPiLoginEntry(authPath, p.providerID)
	if err != nil {
		return Login{}, err
	}
	if renewed == nil || renewed.Access == "" || renewed.Refresh == "" || renewed.Access == login.AccessToken {
		return Login{}, fmt.Errorf("sharedlogin: pi did not renew the %s login", p.providerID)
	}
	account, err := p.Account(ctx, renewed.Access)
	if err != nil {
		return Login{}, err
	}
	refreshed := Login{
		AccessToken:  renewed.Access,
		RefreshToken: renewed.Refresh,
		ExpiresAt:    time.UnixMilli(renewed.Expires),
		AccountID:    account.ID,
		AccountName:  account.Name,
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.issued == nil || len(p.issued) >= maxVerifiedAccounts {
		p.issued = map[string]Login{}
	}
	p.issued[refreshed.AccessToken] = refreshed
	return refreshed, nil
}

// Account is whose login an access token is, as the provider's own check says. A provider with no check
// shares nothing, since a session could then name any account it liked.
func (p *piProvider) Account(ctx context.Context, accessToken string) (Account, error) {
	if p.account == nil {
		return Account{}, fmt.Errorf("sharedlogin: no way to check a %s login", p.providerID)
	}
	return p.account(ctx, accessToken)
}

// piHostRefreshes stands in for the refresh token in a session's copy. Pi will not load a login without
// one, and reading it back as no refresh token keeps the session from offering the copy to the host.
const piHostRefreshes = "deepcove-host-refreshes"

// piLoginEntry is one provider's account sign in, as Pi keeps it in auth.json.
type piLoginEntry struct {
	Type    string `json:"type"`
	Access  string `json:"access"`
	Refresh string `json:"refresh"`
	// Expires is in milliseconds since 1970.
	Expires int64 `json:"expires"`
}

// readPiLoginEntry returns one provider's account sign in, nil when Pi has none for it.
func readPiLoginEntry(path, providerID string) (*piLoginEntry, error) {
	entries, err := readSettings(path)
	if err != nil {
		return nil, err
	}
	raw, ok := entries[providerID]
	if !ok {
		return nil, nil
	}
	var entry piLoginEntry
	if err := json.Unmarshal(raw, &entry); err != nil || entry.Type != "oauth" {
		// An API key, or something this build does not know. Neither is a login to share.
		return nil, nil
	}
	return &entry, nil
}

// writePiLoginEntry sets one provider's login, or removes it when entry is nil. Every other provider's
// entry stays as Pi left it.
func writePiLoginEntry(path, providerID string, entry any) error {
	entries, err := readSettings(path)
	if err != nil {
		return err
	}
	if entry == nil {
		if _, ok := entries[providerID]; !ok {
			return nil
		}
		delete(entries, providerID)
	} else {
		encoded, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		entries[providerID] = encoded
	}
	body, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, body)
}

// piLoginFiles is where Pi keeps one provider's login under a home folder.
type piLoginFiles struct {
	home       string
	providerID string
}

var _ LoginFiles = piLoginFiles{}

// TokenPath is Pi's auth.json, which holds every provider's login.
func (f piLoginFiles) TokenPath() string { return filepath.Join(f.home, ".pi", "agent", "auth.json") }

// Read returns Pi's current login for the provider. Pi has no first run setup to skip, so it always
// counts as done.
func (f piLoginFiles) Read() (Login, bool, error) {
	entry, err := readPiLoginEntry(f.TokenPath(), f.providerID)
	if err != nil || entry == nil || entry.Access == "" {
		return Login{}, true, err
	}
	refreshToken := entry.Refresh
	if refreshToken == piHostRefreshes {
		refreshToken = ""
	}
	return Login{
		AccessToken:  entry.Access,
		RefreshToken: refreshToken,
		ExpiresAt:    time.UnixMilli(entry.Expires),
		AccountID:    piAccountID(entry.Access),
	}, true, nil
}

// piAccountID is the ChatGPT account an access token names, empty when it names none. Not checked: the
// host asks the vendor before it trusts it.
func piAccountID(accessToken string) string {
	var claims codexClaims
	if err := decodeJWTPart(accessToken, 1, &claims); err != nil {
		return ""
	}
	return claims.Auth.AccountID
}

// WriteTokens puts the login in auth.json. Pi reads the file again when it changes.
func (f piLoginFiles) WriteTokens(login Login) error {
	refreshToken := login.RefreshToken
	if refreshToken == "" {
		refreshToken = piHostRefreshes
	}
	return writePiLoginEntry(f.TokenPath(), f.providerID, piLoginEntry{
		Type: "oauth", Access: login.AccessToken, Refresh: refreshToken, Expires: login.ExpiresAt.UnixMilli(),
	})
}

// WriteAccount does nothing: Pi keeps no account beside the tokens.
func (f piLoginFiles) WriteAccount(Login) error { return nil }

// RemoveTokens logs Pi out of the provider.
func (f piLoginFiles) RemoveTokens() error {
	return writePiLoginEntry(f.TokenPath(), f.providerID, nil)
}

// errPiNotOnThisNode is what renewing meets on a node that cannot run Pi.
var errPiNotOnThisNode = errors.New("sharedlogin: this node has no way to run pi")
