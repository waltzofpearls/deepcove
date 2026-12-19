package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/waltzofpearls/deepcove/internal/sharedlogin"
)

// SetSharedLogins serves keeper's logins to the UI and has keeper ask which sessions share. store holds
// the node's login settings.
func (s *Service) SetSharedLogins(keeper *sharedlogin.Keeper, store *SharedLoginStore) {
	s.sharedLogins, s.sharedLoginStore = keeper, store
	keeper.SetSharingCheck(s.sharesLogin)
}

// sharedLoginView is the shared login plus this node's login settings, for the UI. The API key itself
// never leaves the node.
type sharedLoginView struct {
	sharedlogin.Status
	DefaultLoginMode LoginMode `json:"default_login_mode"`
	// SharedLoginDetail says what the shared login holds on this node, for an agent that shares more
	// than one account. Empty for the others.
	SharedLoginDetail string `json:"shared_login_detail,omitempty"`
	// APIKeyProvider names the provider whose key the agent logs in with, empty when it uses none.
	APIKeyProvider string `json:"api_key_provider"`
	HasAPIKey      bool   `json:"has_api_key"`
	APIKeyEnding   string `json:"api_key_ending"`
}

func (s *Service) sharedLoginViewFor(agent string) (sharedLoginView, error) {
	spec, err := resolveAgent(agent)
	if err != nil {
		return sharedLoginView{}, err
	}
	// An agent with no login to share, such as Pi, still has the other login choices.
	var status sharedlogin.Status
	if slices.Contains(spec.LoginModes, LoginShared) {
		status, err = s.sharedLoginStatus(agent)
		if err != nil {
			return sharedLoginView{}, err
		}
	}
	mode, err := s.sharedLoginStore.DefaultLoginMode(agent)
	if err != nil {
		return sharedLoginView{}, err
	}
	view := sharedLoginView{Status: status, DefaultLoginMode: mode}
	view.SharedLoginDetail = s.sharedLoginDetail(spec, status)
	if s.apiKeys != nil && slices.Contains(spec.LoginModes, LoginWithAPIKey) {
		key, err := s.apiKeys.apiKey(spec.API.Provider.ID)
		if err != nil {
			return sharedLoginView{}, err
		}
		view.APIKeyProvider, view.HasAPIKey, view.APIKeyEnding = spec.API.Provider.Name, key != "", apiKeyEnding(key)
	}
	return view, nil
}

// sharedLoginDetail says what a session that shares gets on this node, for an agent with proxied keys:
// the keys the node keeps and the account it is logged in to, or how to set the first one up. A key that
// cannot be read is left out, as it is when the agent starts.
func (s *Service) sharedLoginDetail(agent AgentSpec, status sharedlogin.Status) string {
	if len(agent.API.ProxiedKeys) == 0 || s.apiKeys == nil {
		return ""
	}
	kept, err := s.proxiedKeysKept(agent)
	if err != nil {
		s.logger.Warn("session: could not read every API key this node keeps", "agent", agent.Name, "err", err)
	}
	var ready []string
	for _, proxied := range kept {
		ready = append(ready, proxied.Provider.Name+" key")
	}
	if status.LoggedIn {
		ready = append(ready, agent.SharedAccount)
	}
	if len(ready) == 0 {
		return "Nothing is set up on this node yet. " + agent.SharedLoginSetUp
	}
	return agent.SharedLoginDetail + " Ready now: " + strings.Join(ready, ", ") + "."
}

// sharedLoginStatus is an agent's shared login. Pi has one per provider, which are shown as one: logged
// in when any is, with every account named, and the first login waiting for the user.
func (s *Service) sharedLoginStatus(agent string) (sharedlogin.Status, error) {
	var status sharedlogin.Status
	var accounts []string
	for _, key := range sharedlogin.KeysFor(agent) {
		one, err := s.sharedLogins.Status(key)
		if err != nil {
			return sharedlogin.Status{}, err
		}
		if one.LoggedIn {
			status.LoggedIn = true
			accounts = append(accounts, one.Account)
		}
		if status.Waiting == nil {
			status.Waiting = one.Waiting
		}
	}
	status.Account = strings.Join(slices.DeleteFunc(accounts, func(account string) bool {
		return account == ""
	}), ", ")
	return status, nil
}

// waitingLoginKey is the key of the agent's login that waits for the user, its first key when none does.
func (s *Service) waitingLoginKey(agent string) string {
	keys := sharedlogin.KeysFor(agent)
	for _, key := range keys {
		if one, err := s.sharedLogins.Status(key); err == nil && one.Waiting != nil {
			return key
		}
	}
	return keys[0]
}

// handleGetSharedLogin serves GET /api/shared-logins/{agent}.
func (s *Service) handleGetSharedLogin(w http.ResponseWriter, r *http.Request) {
	if s.sharedLogins == nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "this node shares no logins")
		return
	}
	view, err := s.sharedLoginViewFor(r.PathValue("agent"))
	if err != nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Service) saveAPIKeyFromAnEarlierPage(providerID, key string) error {
	if key == "" {
		return s.apiKeys.removeAPIKey(providerID)
	}
	return s.apiKeys.setAPIKey(providerID, key)
}

// handleSaveLoginSettings serves PUT /api/shared-logins/{agent} with "default_login_mode". It still takes
// "api_key", which a page served by a node on an earlier version sends: the key goes to the agent's
// provider, and an empty one removes it.
func (s *Service) handleSaveLoginSettings(w http.ResponseWriter, r *http.Request) {
	if s.sharedLogins == nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "this node shares no logins")
		return
	}
	agentName := r.PathValue("agent")
	agent, err := resolveAgent(agentName)
	if err != nil || !s.sharedLogins.CanShare(sharedlogin.KeysFor(agentName)[0]) {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, agentName+" has no login settings")
		return
	}
	var req struct {
		DefaultLoginMode *LoginMode `json:"default_login_mode"`
		APIKey           *string    `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.DefaultLoginMode != nil && !slices.Contains(agent.LoginModes, *req.DefaultLoginMode) {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidInput, fmt.Sprintf("%s cannot log in with %q", agentName, *req.DefaultLoginMode))
		return
	}
	if req.APIKey != nil && s.apiKeys != nil && slices.Contains(agent.LoginModes, LoginWithAPIKey) {
		if err := s.saveAPIKeyFromAnEarlierPage(agent.API.Provider.ID, strings.TrimSpace(*req.APIKey)); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
			return
		}
	}
	if req.DefaultLoginMode != nil {
		if err := s.sharedLoginStore.SetDefaultLoginMode(agentName, *req.DefaultLoginMode); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
			return
		}
	}
	view, err := s.sharedLoginViewFor(agentName)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// handleSwitchSharedLogin serves POST /api/shared-logins/{agent}/switch.
func (s *Service) handleSwitchSharedLogin(w http.ResponseWriter, r *http.Request) {
	s.answerWaitingLogin(w, r, (*sharedlogin.Keeper).SwitchToWaitingLogin)
}

// handleKeepSharedLogin serves POST /api/shared-logins/{agent}/keep.
func (s *Service) handleKeepSharedLogin(w http.ResponseWriter, r *http.Request) {
	s.answerWaitingLogin(w, r, func(keeper *sharedlogin.Keeper, _ context.Context, agent string) error {
		return keeper.KeepSharedLogin(agent)
	})
}

func (s *Service) answerWaitingLogin(w http.ResponseWriter, r *http.Request, answer func(*sharedlogin.Keeper, context.Context, string) error) {
	if s.sharedLogins == nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "this node shares no logins")
		return
	}
	agent := r.PathValue("agent")
	err := answer(s.sharedLogins, r.Context(), s.waitingLoginKey(agent))
	if errors.Is(err, sharedlogin.ErrNoWaitingLogin) {
		// Another tab or the Settings page answered first.
		writeErrorCode(w, http.StatusConflict, codeConflict, "That choice was already made.")
		return
	}
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	view, err := s.sharedLoginViewFor(agent)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}
