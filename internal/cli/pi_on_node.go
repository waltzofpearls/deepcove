package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// piInstallTimeLimit is how long installing Pi on this node may take, as for a session with no sandbox.
const piInstallTimeLimit = 5 * time.Minute

// errPiIsBeingInstalled is what a renewal meets while Pi is not on this node yet. The session offers its
// login again later.
var errPiIsBeingInstalled = errors.New("pi is being installed on this node")

// piOnThisNode runs Pi's command line on this node, which is how the node renews the logins Pi shares.
// Pi is installed on first use into a home of its own, so it never meets a session's install.
type piOnThisNode struct {
	home string
	// nodeRun ends when the node shuts down. An install lasts longer than the request that needed it.
	nodeRun context.Context
	logger  *slog.Logger
	// install puts Pi under home. A field so a test can stand in for it.
	install func(ctx context.Context, home string) (string, error)

	mu           sync.Mutex
	isInstalling bool
}

func newPiOnThisNode(nodeRun context.Context, dataDir string, logger *slog.Logger) *piOnThisNode {
	return &piOnThisNode{
		home: filepath.Join(dataDir, "pi-on-node"), nodeRun: nodeRun, logger: logger,
		install: installPi,
	}
}

// run runs pi with args, with configDir as Pi's config folder. What Pi prints is dropped: it can be a
// login.
func (p *piOnThisNode) run(ctx context.Context, configDir string, args ...string) error {
	program, leadingArgs, err := p.installedProgram()
	if err != nil {
		return err
	}
	var problems bytes.Buffer
	cmd := exec.CommandContext(ctx, program, append(leadingArgs, args...)...)
	// Not held up by anything Pi started that outlives it.
	cmd.WaitDelay = time.Second
	// PI_OFFLINE skips the version check and the downloads Pi does at start. Renewing still reaches
	// the vendor.
	cmd.Env = append(append(os.Environ(), piHomeEnv(p.home)...), "PI_CODING_AGENT_DIR="+configDir, "PI_OFFLINE=1")
	cmd.Stderr = &problems
	if err := cmd.Run(); err != nil {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(problems.String()), "\n")
		return fmt.Errorf("%w: %s", err, firstLine)
	}
	return nil
}

// installedProgram is how to run Pi on this node: the program, and the arguments that go before Pi's own.
// When Pi is nowhere, an install starts in the background and this fails for now: installing can take
// longer than a login request may.
func (p *piOnThisNode) installedProgram() (string, []string, error) {
	if program, leadingArgs, ok := piOnPath(); ok {
		return program, leadingArgs, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isInstalling {
		return "", nil, errPiIsBeingInstalled
	}
	if program, leadingArgs, ok := installedPi(p.home); ok {
		return program, leadingArgs, nil
	}
	p.isInstalling = true
	go p.installInBackground()
	return "", nil, errPiIsBeingInstalled
}

// installInBackground installs Pi on the node's own time, not a request's.
func (p *piOnThisNode) installInBackground() {
	ctx, cancel := context.WithTimeout(p.nodeRun, piInstallTimeLimit)
	defer cancel()
	err := os.MkdirAll(p.home, 0o700)
	if err == nil {
		var out string
		if out, err = p.install(ctx, p.home); err != nil {
			lastLine := strings.TrimSpace(out)
			if cut := strings.LastIndex(lastLine, "\n"); cut >= 0 {
				lastLine = lastLine[cut+1:]
			}
			err = fmt.Errorf("%w: %s", err, lastLine)
		}
	}
	if err != nil {
		p.logger.Warn("could not install pi on this node, so it cannot renew the logins pi shares", "err", err)
	} else {
		p.logger.Info("installed pi on this node, to renew the logins pi shares", "home", p.home)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.isInstalling = false
}

// piRunner is how this node runs Pi's command line. nodeRun ends when the node shuts down.
func piRunner(nodeRun context.Context, dataDir string, logger *slog.Logger) func(ctx context.Context, configDir string, args ...string) error {
	return newPiOnThisNode(nodeRun, dataDir, logger).run
}
