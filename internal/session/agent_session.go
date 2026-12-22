package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/waltzofpearls/deepcove/internal/keyproxy"
	"github.com/waltzofpearls/deepcove/internal/llmproxy"
	"github.com/waltzofpearls/deepcove/internal/sandbox"
)

// A machine can host more than one session, so preparing the machine and starting an agent are separate
// steps. The entrypoint does the first, once per sandbox. This does the second, once per session, which
// is what lets a session join a sandbox that booted long ago.

// tmuxSessionName is the tmux session an agent runs in, one per deepcove session.
//
// Derived from the id rather than stored: it has to be computable from a Session alone, by attach,
// preview and the window APIs, without another round trip. It was the constant "main" while a machine
// held exactly one session.
func tmuxSessionName(sessionID string) string { return "deepcove-" + sessionID }

// lockAgent lets one caller at a time start, stop or restart a session's agent, so an attach cannot
// start one in the middle of a login change.
func (s *Service) lockAgent(ctx context.Context, sessionID string) (unlock func(), err error) {
	unlock, err = s.agentLocks.lock(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("session: wait for the agent of %s: %w", sessionID, err)
	}
	return unlock, nil
}

// startAgentSession starts the agent for one session, in its own tmux session and working directory.
//
// Idempotent: an existing tmux session is left alone, which makes Start safe to repeat.
func (s *Service) startAgentSession(ctx context.Context, sess *Session, workdir string) error {
	unlock, err := s.lockAgent(ctx, sess.ID)
	if err != nil {
		return err
	}
	defer unlock()
	return s.startAgentSessionLocked(ctx, sess, workdir)
}

// startAgentSessionLocked is startAgentSession for a caller already holding lockAgent.
func (s *Service) startAgentSessionLocked(ctx context.Context, sess *Session, workdir string) error {
	current, err := s.Get(ctx, sess.ID)
	// A stop before the agent exists kills nothing, so starting it now would undo the stop.
	if err == nil && current.Status == StatusStopped {
		return fmt.Errorf("session: not starting the agent, %s is stopped", sess.ID)
	}
	// A start that waited for setup can hold a mode read before a login change.
	if err == nil && current.LoginMode != sess.LoginMode {
		fresh := *sess
		fresh.LoginMode = current.LoginMode
		sess = &fresh
	}
	name := tmuxSessionName(sess.ID)
	if _, err := s.execTmux(ctx, sess, "has-session", "-t", name); err == nil {
		s.startSavingEscapeSequence(ctx, sess)
		return nil
	}
	// Nobody could say where this session works. Guessing would make a folder somewhere nobody asked
	// for, and on a machine with no sandbox that is a real path on the user's disk.
	if workdir == "" {
		return fmt.Errorf("session: the %s runtime cannot say which folder this session works in", sess.Runtime)
	}

	runtime, err := s.runtimeFor(sess)
	if err != nil {
		return err
	}

	// deepcove creates the folder it chose for the session. If you chose the folder yourself and it is
	// no longer there, deepcove leaves it alone, and the agent tells you it is gone.
	if sess.WorkDir == "" || !workDirIsOnThisMachine(runtime) {
		if _, ok := s.execCapture(ctx, sess, []string{"mkdir", "-p", workdir}); !ok {
			return fmt.Errorf("session: could not create %s", workdir)
		}
	}
	newSession := []string{
		// Set in the same call, ahead of the session, since tmux sizes a pane's history as it makes the
		// pane. Searching the terminal covers this history.
		"set-option", "-g", "history-limit", tmuxHistoryLines, ";",
		// An empty format hides the position and match count tmux prints at the top right while
		// searching, which the search bar covers. -q skips it on a tmux older than 3.6, which lacks it,
		// instead of failing the whole call.
		"set-option", "-gq", "copy-mode-position-format", "", ";",
		"new-session", "-d",
		"-s", name,
		"-n", AgentTmuxWindowName,
		"-c", workdir,
	}
	// env rather than a shell: nothing parses a string we built, and it works on any tmux version.
	launch, err := s.agentLaunchCommand(sess, runtime)
	if err != nil {
		return err
	}
	newSession = append(newSession, launch...)
	if _, err := s.execTmux(ctx, sess, newSession...); err != nil {
		return fmt.Errorf("session: start agent: %w", err)
	}
	s.startSavingEscapeSequence(ctx, sess)

	// Mouse reporting is a server-wide option, so it needs a server, which the first session creates.
	// It is what makes the browser's wheel scroll the pane; tmux's own defaults handle the rest.
	_, _ = s.execTmux(ctx, sess, "set-option", "-g", "mouse", "on")
	// tmux draws its bar in ANSI green, which our palette makes pale. Color 64 is the old bright green,
	// and the palette leaves it alone.
	_, _ = s.execTmux(ctx, sess, "set-option", "-g", "status-style", "bg=colour64,fg=black")
	// Claude copies a drag selection with OSC 52, which tmux only passes on with this. The browser still
	// takes a copy only right after the user's own drag.
	_, _ = s.execTmux(ctx, sess, "set-option", "-g", "set-clipboard", "on")
	return nil
}

// startSavingEscapeSequence pipes the agent's pane into its state folder, for an agent that prints its
// own status. Right after the pane starts, so the agent's first status is caught too. Each call replaces
// the pipe, since -o would close one already there.
func (s *Service) startSavingEscapeSequence(ctx context.Context, sess *Session) {
	agent, err := resolveAgent(sess.Agent)
	if err != nil || agent.AgentStateSource != AgentStateFromEscapeSequence {
		return
	}
	target := tmuxSessionName(sess.ID) + ":" + AgentTmuxWindowName
	if _, err := s.execTmux(ctx, sess, "pipe-pane", "-O", "-t", target, saveEscapeSequenceCommand(sess.ID)); err != nil {
		s.logger.Warn("session: could not save the agent's status", "id", sess.ID, "err", err)
	}
}

// tmuxHistoryLines is how many lines of a pane tmux keeps past the screen, up from its default of
// 2,000, which a long agent session passes quickly.
const tmuxHistoryLines = "10000"

// stopAgentSessionLocked stops a session's agent. Only tmux saying the session is gone counts, since
// anything else may leave the old agent running.
func (s *Service) stopAgentSessionLocked(ctx context.Context, sess *Session) error {
	name := tmuxSessionName(sess.ID)
	// Kill the tmux windows, not the session, or the agent lives on in an open terminal.
	// In one tmux call, so a new tmux window cannot land in between.
	_, _ = s.execTmux(ctx, sess, "kill-window", "-a", "-t", name+":", ";", "kill-window", "-t", name+":")
	_, err := s.execTmux(ctx, sess, "has-session", "-t", name)
	if err == nil {
		return fmt.Errorf("session: the agent of %s is still running", sess.ID)
	}
	var tmuxSaidNo *tmuxExitError
	if errors.As(err, &tmuxSaidNo) {
		return nil
	}
	return fmt.Errorf("session: could not tell whether the agent of %s stopped: %w", sess.ID, err)
}

// agentLaunchCommand starts one session's agent with the environment that belongs to the session rather
// than to the machine. Two sessions on one machine can differ because of this.
func (s *Service) agentLaunchCommand(sess *Session, runtime sandbox.Sandbox) ([]string, error) {
	// The host forwards these, adding the user's API key on the way out so the key never enters the VM.
	baseURL := ""
	switch sess.LoginMode {
	case LoginWithLLMProxy:
		baseURL = s.llmProxyEndpoint(runtime)
	case LoginWithAPIKey:
		baseURL = s.hostLLMEndpoint(runtime)
	}
	agent, err := resolveAgent(sess.Agent)
	if err != nil {
		return nil, err
	}
	// env's options have to come before any assignment, or env reads them as the command to run.
	//
	// Cleared either way. Off has to mean off, whatever the machine, the image or a setup script left
	// behind, and a machine built before this setting existed still holds the address on its init.
	argv := []string{"env"}
	for _, name := range agent.API.ClearEnv {
		argv = append(argv, "-u", name)
	}
	argv = append(argv, "DEEPCOVE_SESSION_ID="+sess.ID)
	if baseURL != "" {
		argv = append(argv,
			agent.API.BaseURLEnv+"="+baseURL,
			// Carries the session id, which is how the host tells apart sessions sharing a machine. The
			// proxy and the provider never see it: it is replaced on the way out.
			agent.API.TokenEnv+"="+llmproxy.AuthToken(sess.ID))
	}
	argv = append(argv, s.proxiedKeyEnv(sess, agent)...)
	provisioner, ok := runtime.(sandbox.AgentProvisioner)
	if !ok {
		return nil, fmt.Errorf("session: the %s runtime cannot say what starts its agent", sess.Runtime)
	}
	launch, err := provisioner.AgentLaunchCommand(sandbox.ID(sess.SandboxID), sess.Agent)
	if err != nil {
		return nil, fmt.Errorf("session: what starts the agent: %w", err)
	}
	return append(argv, launch...), nil
}

// proxiedKeyEnv is what a session that shares the node's logins needs to use the node's API keys through
// the key proxy: a stand-in for each key the node keeps now, and where the guest keeps the proxy's
// pieces. The guest's launch script puts the stand-ins in place only when it can also lead the agent to
// the proxy. A key that cannot be read is no reason to keep the agent from starting, so it is left out.
func (s *Service) proxiedKeyEnv(sess *Session, agent AgentSpec) []string {
	shares, err := s.sharesNodeLogins(sess)
	if err != nil {
		s.logger.Warn("session: could not tell whether it shares the node's logins, so the agent starts without the node's API keys", "id", sess.ID, "err", err)
	}
	if !shares {
		s.keysGivenAtAgentStart.Delete(sess.ID)
		return nil
	}
	kept, err := s.proxiedKeysKept(agent)
	if err != nil {
		s.logger.Warn("session: could not read the node's API keys, so the agent starts without them", "id", sess.ID, "err", err)
	}
	given := make([]string, 0, len(kept))
	for _, proxied := range kept {
		given = append(given, proxied.Provider.ID)
	}
	s.keysGivenAtAgentStart.Store(sess.ID, given)
	if len(kept) == 0 {
		return nil
	}
	standIns := make([]string, 0, len(kept))
	for _, proxied := range kept {
		standIns = append(standIns, proxied.Env+"="+proxied.standIn(sess.ID))
	}
	return []string{
		"DEEPCOVE_PROXIED_KEYS=" + strings.Join(standIns, " "),
		"DEEPCOVE_KEY_PROXY_NAMES=" + strings.Join(keyproxy.Hosts(), " "),
		"DEEPCOVE_KEY_PROXY_HOSTS=" + keyproxy.GuestHostsPath,
		"DEEPCOVE_KEY_PROXY_CA=" + keyproxy.GuestCAPath,
	}
}

// reportNewKeysNotice says which API keys the node got after this session's agent started. The agent
// holds a stand-in only for the keys there were then, so it uses a later one once it is started again.
// keptByAgent carries the keys the node keeps from one session to the next, so a list reads them once.
func (s *Service) reportNewKeysNotice(sess *Session, keptByAgent map[string][]ProxiedKey) {
	given, known := s.keysGivenAtAgentStart.Load(sess.ID)
	if !known || sess.Status != StatusRunning {
		return
	}
	agent, err := resolveAgent(sess.Agent)
	if err != nil {
		return
	}
	if shares, err := s.sharesNodeLogins(sess); err != nil || !shares {
		return
	}
	kept, alreadyRead := keptByAgent[sess.Agent]
	if !alreadyRead {
		// A key that cannot be read is not one to announce, so the error is left to the next start to report.
		kept, _ = s.proxiedKeysKept(agent)
		keptByAgent[sess.Agent] = kept
	}
	var added []string
	for _, proxied := range kept {
		// The session's own key wins at every start, so a stop and start would not bring the node's.
		if sess.Env[proxied.Env] == "" && !slices.Contains(given.([]string), proxied.Provider.ID) {
			added = append(added, proxied.Provider.Name)
		}
	}
	sess.NewKeysNotice = newKeysNotice(agent.DisplayName, added)
}

// newKeysNotice is the line for the session page, empty when no provider's key was added.
func newKeysNotice(agentName string, providers []string) string {
	if len(providers) == 0 {
		return ""
	}
	named, verb, use := "A "+providers[0]+" key", "was", "it"
	if strings.ContainsAny(providers[0][:1], "AEIOU") {
		named = "An " + providers[0] + " key"
	}
	if last := len(providers) - 1; last > 0 {
		named, verb, use = strings.Join(providers[:last], ", ")+" and "+providers[last]+" keys", "were", "them"
	}
	return fmt.Sprintf("%s %s added after %s started. Stop and start this session to use %s. Your conversation is kept.", named, verb, agentName, use)
}

// proxiedKeysKept are the agent's proxied keys the node keeps a key for now. Only those get a stand-in,
// since an agent takes a stand-in to mean it can use that provider and may pick it by itself.
// A key that cannot be read is left out and reported, and the others are still returned.
func (s *Service) proxiedKeysKept(agent AgentSpec) ([]ProxiedKey, error) {
	if s.apiKeys == nil {
		return nil, nil
	}
	var kept []ProxiedKey
	var unreadable []error
	for _, proxied := range agent.API.ProxiedKeys {
		key, err := s.apiKeys.apiKey(proxied.Provider.ID)
		if err != nil {
			unreadable = append(unreadable, err)
			continue
		}
		if key != "" {
			kept = append(kept, proxied)
		}
	}
	return kept, errors.Join(unreadable...)
}

// sessionWorkDir is the folder this session's agent works in: the one it was given, else whatever its
// runtime says. Empty when nothing can say, which callers refuse rather than paper over: /workspace is
// a folder inside a guest, and on a machine with no sandbox it would be one at the root of the disk.
func (s *Service) sessionWorkDir(sess *Session) string {
	if sess.WorkDir != "" {
		return sess.WorkDir
	}
	provisioner, err := s.agentProvisionerFor(sess)
	if err != nil {
		return ""
	}
	sharedFolders, err := validateSharedFolderRequests(sess.SharedFolders)
	if err != nil {
		return ""
	}
	return provisioner.WorkDir(sess.ID, sharedFolders)
}

// setupPollInterval is how often the machine is asked whether its setup has finished.
const setupPollInterval = 2 * time.Second

// setupWaitTimeout bounds that wait. Generous: a cold machine installs packages and the agent.
const setupWaitTimeout = 5 * time.Minute

// ensureAgentAfterSetup waits for the machine's setup to finish, then starts the agent.
//
// tmux only exists once setup has installed it, and setup can take a minute, so this runs in the
// background and Create returns without waiting. The UI already shows the machine setting up.
func (s *Service) ensureAgentAfterSetup(sess *Session, workdir string) {
	ctx, cancel := context.WithTimeout(context.Background(), setupWaitTimeout)
	defer cancel()

	for {
		// The session can be deleted or stopped while this waits. Deleted reads as still installing, so
		// the wait would run its full five minutes; stopped would end with this starting the agent for
		// a session the user just stopped.
		current, err := s.Get(ctx, sess.ID)
		if errors.Is(err, ErrNotFound) {
			return
		}
		if err == nil && current.Status == StatusStopped {
			return
		}

		// The machine is asked, not the row: the row reads as starting while this wait runs.
		switch s.bootstrapOf(ctx, sess).Status {
		case BootstrapErrored:
			s.logger.Warn("machine setup failed, so no agent was started", "id", sess.ID)
			return
		case BootstrapReady:
			if err := s.startAgentSession(ctx, sess, workdir); err != nil {
				s.logger.Warn("could not start the agent", "id", sess.ID, "err", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			s.logger.Warn("gave up waiting for the machine to finish setting up", "id", sess.ID)
			return
		case <-time.After(setupPollInterval):
		}
	}
}
