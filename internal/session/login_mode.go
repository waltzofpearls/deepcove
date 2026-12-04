package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/waltzofpearls/deepcove/internal/llmproxy"
	"github.com/waltzofpearls/deepcove/internal/sandbox"
	"github.com/waltzofpearls/deepcove/internal/sharedlogin"
)

// loginModeOrDefault is the mode a new session gets. A default it cannot use falls back to its own
// login. A mode asked for that it cannot use is refused.
func (s *Service) loginModeOrDefault(asked LoginMode, agent AgentSpec, runtime sandbox.Sandbox, onWorkspaceVM bool) (LoginMode, error) {
	if asked != "" {
		return asked, s.checkLoginMode(asked, agent, runtime, onWorkspaceVM)
	}
	mode := LoginShared
	if s.sharedLoginStore != nil {
		var err error
		if mode, err = s.sharedLoginStore.DefaultLoginMode(agent.Name); err != nil {
			return "", err
		}
	}
	if s.checkLoginMode(mode, agent, runtime, onWorkspaceVM) != nil {
		return LoginInSession, nil
	}
	return mode, nil
}

func (s *Service) checkLoginMode(mode LoginMode, agent AgentSpec, runtime sandbox.Sandbox, onWorkspaceVM bool) error {
	if !slices.Contains(agent.LoginModes, mode) {
		return fmt.Errorf("%w: %s cannot log in with %q", ErrInvalidInput, agent.Name, mode)
	}
	isSandboxless := workDirIsOnThisMachine(runtime)
	forwards := s.hostLLMEndpoint(runtime) != ""
	switch mode {
	case LoginShared:
		// The workspace VM's login is the machine's, so any session on it may ask for it.
		if isSandboxless && !onWorkspaceVM {
			return fmt.Errorf("%w: a session with no sandbox uses the login already on its machine", ErrInvalidInput)
		}
	case LoginWithAPIKey:
		if !forwards {
			return fmt.Errorf("%w: this runtime cannot add the saved API key on the way out", ErrInvalidInput)
		}
		hasKey, err := s.hasAPIKey(agent)
		if err != nil {
			return err
		}
		if !hasKey {
			return fmt.Errorf("%w: no API key is saved. Add one in Settings", ErrInvalidInput)
		}
	case LoginWithLLMProxy:
		proxy := s.LLMProxy()
		if proxy.URL == "" {
			return fmt.Errorf("%w: this node has no LLM proxy. Add one in Settings", ErrInvalidInput)
		}
		// A runtime the host cannot forward for has its agent call the proxy itself, so nothing on the way
		// can add them.
		if !forwards && len(proxy.Headers) > 0 {
			return fmt.Errorf("%w: this runtime cannot add the LLM proxy's headers", ErrInvalidInput)
		}
	}
	return nil
}

func (s *Service) loginModeChangeable(sess *Session, mode LoginMode) error {
	// A start launches the agent itself, from the mode it read when it began.
	if sess.Status == StatusStarting {
		return fmt.Errorf("%w: the session is starting. Try again in a moment", ErrInvalidInput)
	}
	agent, err := resolveAgent(sess.Agent)
	if err != nil {
		return err
	}
	runtime, err := s.runtimeFor(sess)
	if err != nil {
		return err
	}
	return s.checkLoginMode(mode, agent, runtime, sess.OnWorkspaceVM)
}

// changesAgentEnv says whether a change needs the agent restarted. Shared and its own login differ only
// in files the guest manages.
func changesAgentEnv(from, to LoginMode) bool {
	routed := func(mode LoginMode) bool { return mode == LoginWithAPIKey || mode == LoginWithLLMProxy }
	return from != to && (routed(from) || routed(to))
}

// loginModeChangeTimeout bounds one change, including the wait for the shared login.
const loginModeChangeTimeout = time.Minute

// SetLoginMode changes how one session logs in. A change to or from the API key or the LLM proxy
// restarts the agent.
func (s *Service) SetLoginMode(ctx context.Context, id string, mode LoginMode) (*Session, error) {
	// Held for the whole change, so nothing starts the agent between its stop and its start.
	unlock, err := s.lockAgent(ctx, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	// From here the change belongs to the node, so a browser that gives up cannot leave it half done.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginModeChangeTimeout)
	defer cancel()
	sess, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if sess.LoginMode == mode {
		return sess, nil
	}
	if err := s.loginModeChangeable(sess, mode); err != nil {
		return nil, err
	}
	previous := sess.LoginMode
	if err := s.repo.UpdateLoginMode(ctx, placeholderOwner, id, mode, time.Now().UTC()); err != nil {
		return nil, err
	}
	sess.LoginMode = mode
	if sess.Status != StatusRunning || !changesAgentEnv(previous, mode) {
		return sess, nil
	}
	// The row has to match the running agent, so a change that does not take goes back.
	putBack := func() {
		sess.LoginMode = previous
		if err := s.repo.UpdateLoginMode(ctx, placeholderOwner, id, previous, time.Now().UTC()); err != nil {
			s.logger.Error("could not undo the login mode change", "id", id, "err", err)
		}
	}
	if err := s.stopAgentSessionLocked(ctx, sess); err != nil {
		putBack()
		// The kill may have worked even if the check could not tell. Starting it the old way does nothing to
		// a running agent and brings back a killed one.
		if rerr := s.startAgentSessionLocked(ctx, sess, s.sessionWorkDir(sess)); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return nil, fmt.Errorf("session: could not change how it logs in, the agent did not stop: %w", err)
	}
	if mode == LoginShared {
		s.waitForSharedLogin(ctx, sess)
	}
	if err := s.startAgentSessionLocked(ctx, sess, s.sessionWorkDir(sess)); err != nil {
		// The old agent is gone, so start it the way it was rather than leave none.
		putBack()
		if rerr := s.startAgentSessionLocked(ctx, sess, s.sessionWorkDir(sess)); rerr != nil {
			return nil, fmt.Errorf("session: the agent did not restart: %w", errors.Join(err, rerr))
		}
		return nil, fmt.Errorf("session: could not change how it logs in, the agent was restarted unchanged: %w", err)
	}
	return sess, nil
}

// sharesLogin says whether a session uses the shared login now. The workspace VM has no session of its
// own, so it follows the node's default.
func (s *Service) sharesLogin(agent, sessionID string) (bool, error) {
	if sessionID == workspaceVMHomeDiskID {
		mode, err := s.sharedLoginStore.DefaultLoginMode(agent)
		return mode == LoginShared, err
	}
	if mode, ok := s.creatingLoginModes.Load(sessionID); ok {
		return mode == LoginShared, nil
	}
	sess, err := s.repo.Get(context.Background(), placeholderOwner, sessionID)
	if err != nil {
		return false, err
	}
	return sess.LoginMode == LoginShared, nil
}

// APIKeyFor is the key the host adds to requests from session sessionID on VM sandboxID, with the
// provider of that session's agent. The key is empty when that session does not use one. A session on
// another VM is refused, so no VM can spend the key.
func (s *Service) APIKeyFor(sandboxID sandbox.ID, sessionID, tokenHeader string) (llmproxy.APIKey, error) {
	sess, err := s.repo.Get(context.Background(), placeholderOwner, sessionID)
	if err != nil {
		return llmproxy.APIKey{}, err
	}
	if sess.SandboxID != string(sandboxID) {
		return llmproxy.APIKey{}, fmt.Errorf("session %s does not run on this VM", sessionID)
	}
	return s.apiKeyForSession(sess, tokenHeader)
}

// APIKeyForSessionWithoutSandbox is the key the host adds to requests from a session with no sandbox,
// which reach it on deepcove's local address. A session in a VM is refused, since it has a channel of
// its own.
func (s *Service) APIKeyForSessionWithoutSandbox(sessionID, tokenHeader string) (llmproxy.APIKey, error) {
	sess, err := s.repo.Get(context.Background(), placeholderOwner, sessionID)
	if err != nil {
		return llmproxy.APIKey{}, err
	}
	if sess.Runtime != RuntimeSandboxless {
		return llmproxy.APIKey{}, fmt.Errorf("session %s runs in a sandbox, which has its own way out", sessionID)
	}
	return s.apiKeyForSession(sess, tokenHeader)
}

// apiKeyForSession is the user's key with the provider of the session's agent, or an empty key when the
// session does not log in with one. tokenHeader is the header the request named its session in.
func (s *Service) apiKeyForSession(sess *Session, tokenHeader string) (llmproxy.APIKey, error) {
	if sess.LoginMode != LoginWithAPIKey {
		return llmproxy.APIKey{}, nil
	}
	agent, err := resolveAgent(sess.Agent)
	if err != nil {
		return llmproxy.APIKey{}, err
	}
	keyOwner, err := apiKeyOwnerFor(agent, tokenHeader)
	if err != nil {
		return llmproxy.APIKey{}, err
	}
	key, err := s.sharedLoginStore.APIKey(keyOwner.Name)
	if err != nil {
		return llmproxy.APIKey{}, err
	}
	if key == "" {
		return llmproxy.APIKey{}, fmt.Errorf("no %s API key is saved. Add one in Settings", keyOwner.DisplayName)
	}
	return llmproxy.APIKey{Key: key, Provider: keyOwner.API.Provider}, nil
}

// apiKeyOwners are the agents whose saved API key agent logs in with: its own, unless it has none and
// uses other agents' keys, as Pi does.
func apiKeyOwners(agent AgentSpec) []AgentSpec {
	if len(agent.API.KeysFrom) == 0 {
		return []AgentSpec{agent}
	}
	owners := make([]AgentSpec, 0, len(agent.API.KeysFrom))
	for _, name := range agent.API.KeysFrom {
		owners = append(owners, agents[name])
	}
	return owners
}

// apiKeyOwnerFor picks the agent whose key one request needs. An agent with several providers sends each
// a request in that provider's own header, so the header the session token came in says which.
func apiKeyOwnerFor(agent AgentSpec, tokenHeader string) (AgentSpec, error) {
	owners := apiKeyOwners(agent)
	if len(owners) == 1 {
		return owners[0], nil
	}
	for _, owner := range owners {
		if owner.API.Provider.KeyHeader == tokenHeader {
			return owner, nil
		}
	}
	return AgentSpec{}, fmt.Errorf("%s has no API key for a request that names its session in %q", agent.DisplayName, tokenHeader)
}

// hasAPIKey reports whether a key is saved that agent can log in with.
func (s *Service) hasAPIKey(agent AgentSpec) (bool, error) {
	if s.sharedLoginStore == nil {
		return false, nil
	}
	for _, owner := range apiKeyOwners(agent) {
		key, err := s.sharedLoginStore.APIKey(owner.Name)
		if err != nil || key != "" {
			return key != "", err
		}
	}
	return false, nil
}

// waitForSharedLogin waits, up to a limit, for a VM back on sharing to get the login before its agent
// starts. An agent started without it asks the user to log in.
func (s *Service) waitForSharedLogin(ctx context.Context, sess *Session) {
	if sess.OnWorkspaceVM || s.sharedLogins == nil {
		return
	}
	if status, err := s.sharedLogins.Status(sess.Agent); err != nil || !status.LoggedIn {
		return
	}
	files := sharedlogin.LoginFilesFor(sess.Agent, sandbox.SandboxedAgentHome)
	if files == nil {
		return
	}
	waitCtx, cancel := context.WithTimeout(ctx, s.sharedLoginWaitLimit)
	defer cancel()
	for {
		if _, ok := s.execCapture(waitCtx, sess, []string{"test", "-s", files.TokenPath()}); ok {
			return
		}
		select {
		case <-waitCtx.Done():
			s.logger.Warn("starting the agent before the shared login reached it", "id", sess.ID)
			return
		case <-time.After(s.sharedLoginWaitEvery):
		}
	}
}
