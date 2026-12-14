package sharedlogin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/waltzofpearls/deepcove/internal/llmproxy"
)

// PiKeyProvider is a model provider whose API key the host keeps for Pi.
type PiKeyProvider struct {
	// ID is Pi's name for the provider.
	ID   string
	Name string
	// URL is where Pi itself sends the provider's requests. A session never chooses where the host sends
	// a key, so it is fixed here.
	URL string
}

// piKeyProviders are the providers whose API key the host keeps. The addresses are Pi's own.
var piKeyProviders = []PiKeyProvider{
	{ID: "anthropic", Name: "Anthropic", URL: "https://api.anthropic.com"},
	{ID: "openai", Name: "OpenAI", URL: "https://api.openai.com/v1"},
	{ID: "google", Name: "Gemini", URL: "https://generativelanguage.googleapis.com/v1beta"},
	{ID: "xai", Name: "xAI", URL: "https://api.x.ai/v1"},
	{ID: "deepseek", Name: "DeepSeek", URL: "https://api.deepseek.com"},
	{ID: "mistral", Name: "Mistral", URL: "https://api.mistral.ai"},
	{ID: "groq", Name: "Groq", URL: "https://api.groq.com/openai/v1"},
}

// PiKeyProviderByID finds one of them by Pi's name for it.
func PiKeyProviderByID(providerID string) (PiKeyProvider, bool) {
	for _, provider := range piKeyProviders {
		if provider.ID == providerID {
			return provider, true
		}
	}
	return PiKeyProvider{}, false
}

// piSessionKey is what a sharing session holds in place of an API key. Pi reads it as the name of a
// variable, which deepcove sets to the session's own token, so the host knows which session is asking
// and adds the real key on the way out.
const piSessionKey = "$DEEPCOVE_LLM_TOKEN"

// piKeyOffered marks a key the user typed in a session, so the keeper takes it as a login to share.
const piKeyOffered = "api-key"

// piKeyNeverExpires is the expiry of a key, far enough ahead that the keeper never renews it.
var piKeyNeverExpires = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// piKeyProvider fits an API key into the keeper, which is built for logins: a key is never renewed, and
// the account it belongs to is the key itself.
type piKeyProvider struct {
	name string
}

// Refresh returns the key as it is.
func (p piKeyProvider) Refresh(ctx context.Context, login Login) (Login, error) {
	account, err := p.Account(ctx, login.AccessToken)
	if err != nil {
		return Login{}, err
	}
	login.ExpiresAt, login.AccountID, login.AccountName = piKeyNeverExpires, account.ID, account.Name
	return login, nil
}

// Account names a key by its last characters. Two keys are two accounts, so a second key for one
// provider waits for the user, as a second account does.
func (p piKeyProvider) Account(_ context.Context, key string) (Account, error) {
	if key == "" || key == piSessionKey {
		return Account{}, errors.New("sharedlogin: that is not an API key")
	}
	name := p.name + " API key"
	if len(key) >= 12 {
		name += " ending " + key[len(key)-4:]
	}
	return Account{ID: piKeyFingerprint(key), Name: name}, nil
}

// SessionCopy takes the key out of what a session is sent. The key stays on the host.
func (piKeyProvider) SessionCopy(login Login) Login {
	login.AccessToken = piSessionKey
	return login
}

func piKeyFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// PiAPIKey is the API key the host keeps for one of Pi's providers, empty when it keeps none.
func (k *Keeper) PiAPIKey(providerID string) (string, error) {
	if _, ok := PiKeyProviderByID(providerID); !ok {
		return "", fmt.Errorf("sharedlogin: no API key is kept for %q", providerID)
	}
	// Not under the keeper's lock: a key is never renewed, and every request of Pi's asks here, so it
	// must not wait while another provider's login is renewed.
	login, _, err := k.store.Load(piKeyPrefix + providerID)
	return login.AccessToken, err
}

// piKeyEntry is one provider's API key, as Pi keeps it in auth.json.
type piKeyEntry struct {
	Type string `json:"type"`
	Key  string `json:"key"`
}

// piKeyFiles is where Pi keeps one provider's API key under a home folder.
type piKeyFiles struct {
	home       string
	providerID string
}

var _ LoginFiles = piKeyFiles{}

// TokenPath is Pi's auth.json, which holds every provider's login.
func (f piKeyFiles) TokenPath() string { return filepath.Join(f.home, ".pi", "agent", "auth.json") }

// goesToHost reports whether the provider's requests go to the host. Only then does the stand-in mean
// anything, so only then is a key taken or a stand-in written.
func (f piKeyFiles) goesToHost() bool {
	providers, err := readPiModelProviders(f.modelsPath())
	return err == nil && isPointedAtHost(providers, f.providerID)
}

// entry returns the provider's API key entry. isOtherLogin reports a login that is the user's own and
// stays as it is: an account sign in, a key Pi works out when it runs, or any login of a provider whose
// requests do not go to the host. The stand-in is the host's own and is returned wherever requests go.
func (f piKeyFiles) entry() (entry piKeyEntry, isOtherLogin bool, err error) {
	entries, err := readSettings(f.TokenPath())
	if err != nil {
		return piKeyEntry{}, false, err
	}
	raw, ok := entries[f.providerID]
	if !ok {
		// Holds with no login at all: nothing is written for a provider sent elsewhere.
		return piKeyEntry{}, !f.goesToHost(), nil
	}
	if err := json.Unmarshal(raw, &entry); err != nil || entry.Type != "api_key" {
		return piKeyEntry{}, true, nil
	}
	if entry.Key == piSessionKey {
		return entry, false, nil
	}
	if !isLiteralPiKey(entry.Key) || !f.goesToHost() {
		return piKeyEntry{}, true, nil
	}
	return entry, false, nil
}

// isLiteralPiKey reports whether Pi sends key as it is written. Pi runs one that starts with "!" as a
// command, and fills in a variable wherever it finds a "$".
func isLiteralPiKey(key string) bool {
	return !strings.HasPrefix(key, "!") && !strings.Contains(key, "$")
}

// Read returns the key a user typed in this session, as a login to offer the host, or the stand-in
// the host handed out. A stand-in left from before the user sent the provider elsewhere is cleared
// here, since it would be sent there as if it were a key.
func (f piKeyFiles) Read() (Login, bool, error) {
	entry, _, err := f.entry()
	if err != nil || entry.Key == "" {
		return Login{}, true, err
	}
	if entry.Key == piSessionKey {
		if !f.goesToHost() {
			return Login{}, true, f.RemoveTokens()
		}
		return Login{AccessToken: piSessionKey}, true, nil
	}
	return Login{
		AccessToken:  entry.Key,
		RefreshToken: piKeyOffered,
		ExpiresAt:    piKeyNeverExpires,
		AccountID:    piKeyFingerprint(entry.Key),
	}, true, nil
}

// WriteTokens puts the stand-in in auth.json. Pi reads the file again when it changes. The file is read
// again first: a key the user typed while the host was asked is another key than the host keeps, and it
// stays to be offered in the next round.
func (f piKeyFiles) WriteTokens(login Login) error {
	entry, isOtherLogin, err := f.entry()
	if err != nil || isOtherLogin {
		return err
	}
	if entry.Key != "" && entry.Key != piSessionKey && piKeyFingerprint(entry.Key) != login.AccountID {
		return nil
	}
	return writePiLoginEntry(f.TokenPath(), f.providerID, piKeyEntry{Type: "api_key", Key: login.AccessToken})
}

// WriteAccount does nothing: Pi keeps no account beside the key.
func (f piKeyFiles) WriteAccount(Login) error { return nil }

// RemoveTokens takes the stand-in out of auth.json. A key the user typed is never removed.
func (f piKeyFiles) RemoveTokens() error {
	if entry, _, err := f.entry(); err != nil || entry.Key != piSessionKey {
		return err
	}
	return writePiLoginEntry(f.TokenPath(), f.providerID, nil)
}

func (f piKeyFiles) modelsPath() string { return piModelsPath(f.home) }

// piModelsPath is Pi's models file, where a provider's address can be set.
func piModelsPath(home string) string { return filepath.Join(home, ".pi", "agent", "models.json") }

// piHostAddress is where a guest sends one provider's requests for the host to add the key it keeps.
func piHostAddress(providerID string) string {
	return llmproxy.LLMEndpoint() + llmproxy.PiProvidersPath + "/" + providerID
}

// readPiModelProviders returns what Pi's models file sets for each provider, empty with no file.
func readPiModelProviders(path string) (map[string]map[string]json.RawMessage, error) {
	var models struct {
		Providers map[string]map[string]json.RawMessage `json:"providers"`
	}
	if err := readJSONIfThere(path, &models); err != nil {
		return nil, fmt.Errorf("sharedlogin: read %s: %w", path, err)
	}
	return models.Providers, nil
}

func isPointedAtHost(providers map[string]map[string]json.RawMessage, providerID string) bool {
	var address string
	_ = json.Unmarshal(providers[providerID]["baseUrl"], &address)
	return address == piHostAddress(providerID) && !hasModelWithOwnAddress(providers[providerID])
}

// hasModelWithOwnAddress reports a model the user gave an address of its own. Pi uses that one over the
// provider's, so the model's requests do not go to the host.
func hasModelWithOwnAddress(provider map[string]json.RawMessage) bool {
	var models []struct {
		BaseURL string `json:"baseUrl"`
	}
	_ = json.Unmarshal(provider["models"], &models)
	for _, model := range models {
		if model.BaseURL != "" {
			return true
		}
	}
	return false
}

// PointPiAtHost sets, in Pi's models file under home, the address of each provider whose API key the
// host keeps: the host itself, which adds the key on the way out. A provider the user gave an address
// of their own, or a model with one, keeps it, and its key is then not shared. Everything else in the file stays as the user
// wrote it. Pi reads the file only when it starts.
func PointPiAtHost(home string) error {
	path := piModelsPath(home)
	// A file that does not parse is the user's to fix, so it is left as it is.
	var models map[string]json.RawMessage
	if err := readJSONIfThere(path, &models); err != nil {
		return fmt.Errorf("sharedlogin: read %s: %w", path, err)
	}
	if models == nil {
		models = map[string]json.RawMessage{}
	}
	var providers map[string]map[string]json.RawMessage
	if raw, ok := models["providers"]; ok {
		if err := json.Unmarshal(raw, &providers); err != nil {
			return fmt.Errorf("sharedlogin: read the providers in %s: %w", path, err)
		}
	}
	if providers == nil {
		providers = map[string]map[string]json.RawMessage{}
	}
	isChanged := false
	for _, provider := range piKeyProviders {
		if _, hasAddress := providers[provider.ID]["baseUrl"]; hasAddress || hasModelWithOwnAddress(providers[provider.ID]) {
			continue
		}
		address, err := json.Marshal(piHostAddress(provider.ID))
		if err != nil {
			return err
		}
		if providers[provider.ID] == nil {
			providers[provider.ID] = map[string]json.RawMessage{}
		}
		providers[provider.ID]["baseUrl"] = address
		isChanged = true
	}
	if !isChanged {
		return nil
	}
	var err error
	if models["providers"], err = json.Marshal(providers); err != nil {
		return err
	}
	body, err := json.MarshalIndent(models, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, body)
}
