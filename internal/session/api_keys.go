package session

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/waltzofpearls/deepcove/internal/llmproxy"
)

// SetAPIKeys has the service keep the user's API keys in store, and serve them to the UI.
func (s *Service) SetAPIKeys(store *APIKeyStore) { s.apiKeys = store }

// apiKeyView is one provider and whether this node holds a key for it. The key itself never leaves the
// node.
type apiKeyView struct {
	Provider   string `json:"provider"`
	Name       string `json:"name"`
	KeyExample string `json:"key_example"`
	// UsedBy are the agents whose sessions can log in with the key.
	UsedBy []string `json:"used_by"`
	// ReadAtStart are the ones among them that only find a first key when they start.
	ReadAtStart []string `json:"read_at_start"`
	HasKey      bool     `json:"has_key"`
	// KeyEnding is the key's last four characters, empty when it is too short to spare them.
	KeyEnding string `json:"key_ending"`
}

// apiKeyViews lists every provider an agent can use a key for.
func (s *Service) apiKeyViews() ([]apiKeyView, error) {
	views := []apiKeyView{}
	for _, provider := range llmproxy.Providers() {
		usedBy, readAtStart := agentsThatUseAPIKeyFor(provider)
		if len(usedBy) == 0 {
			continue
		}
		key, err := s.apiKeys.apiKey(provider.ID)
		if err != nil {
			return nil, err
		}
		views = append(views, apiKeyView{
			Provider: provider.ID, Name: provider.Name, KeyExample: provider.KeyExample,
			UsedBy: usedBy, ReadAtStart: readAtStart, HasKey: key != "", KeyEnding: apiKeyEnding(key),
		})
	}
	return views, nil
}

// agentsThatUseAPIKeyFor names the agents that can log in with the user's key for provider. readAtStart
// are the ones that use it through the key proxy, which hands out a stand-in when the agent starts.
func agentsThatUseAPIKeyFor(provider llmproxy.Provider) (usedBy, readAtStart []string) {
	for _, agent := range agents {
		isProxied := slices.ContainsFunc(agent.API.ProxiedKeys, func(proxied ProxiedKey) bool {
			return proxied.Provider.ID == provider.ID
		})
		switch {
		case isProxied:
			usedBy, readAtStart = append(usedBy, agent.DisplayName), append(readAtStart, agent.DisplayName)
		case agent.API.Provider.ID == provider.ID && slices.Contains(agent.LoginModes, LoginWithAPIKey):
			usedBy = append(usedBy, agent.DisplayName)
		}
	}
	sort.Strings(usedBy)
	sort.Strings(readAtStart)
	return usedBy, readAtStart
}

func apiKeyEnding(key string) string {
	if len(key) <= 4 {
		return ""
	}
	return key[len(key)-4:]
}

// handleListAPIKeys serves GET /api/api-keys.
func (s *Service) handleListAPIKeys(w http.ResponseWriter, _ *http.Request) {
	if s.apiKeys == nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "this node keeps no API keys")
		return
	}
	s.writeAPIKeys(w)
}

// handleSaveAPIKey serves PUT /api/api-keys/{provider} with "key".
func (s *Service) handleSaveAPIKey(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.apiKeyProvider(w, r)
	if !ok {
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidInput, "the key is empty")
		return
	}
	if err := s.apiKeys.setAPIKey(provider.ID, key); err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	s.writeAPIKeys(w)
}

// handleRemoveAPIKey serves DELETE /api/api-keys/{provider}.
func (s *Service) handleRemoveAPIKey(w http.ResponseWriter, r *http.Request) {
	provider, ok := s.apiKeyProvider(w, r)
	if !ok {
		return
	}
	if err := s.apiKeys.removeAPIKey(provider.ID); err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	s.writeAPIKeys(w)
}

// apiKeyProvider is the provider a request names. It answers the request itself when there is none.
func (s *Service) apiKeyProvider(w http.ResponseWriter, r *http.Request) (llmproxy.Provider, bool) {
	if s.apiKeys != nil {
		for _, provider := range llmproxy.Providers() {
			if usedBy, _ := agentsThatUseAPIKeyFor(provider); provider.ID == r.PathValue("provider") && len(usedBy) > 0 {
				return provider, true
			}
		}
	}
	writeErrorCode(w, http.StatusNotFound, codeNotFound, "this node keeps no API key for "+r.PathValue("provider"))
	return llmproxy.Provider{}, false
}

func (s *Service) writeAPIKeys(w http.ResponseWriter) {
	views, err := s.apiKeyViews()
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, views)
}
