package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/waltzofpearls/deepcove/internal/session"
)

// piOnThisNode runs Pi's command line on this node, which is how the node renews the logins Pi shares.
// Pi is installed on first use into the agent home, where a session with no sandbox puts it too.
type piOnThisNode struct {
	agentHome string
	// installing makes installs one at a time: two would write the same files.
	installing sync.Mutex
}

func newPiOnThisNode(dataDir string) *piOnThisNode {
	return &piOnThisNode{agentHome: filepath.Join(dataDir, "sandboxless", "agent-home")}
}

// run runs pi with args, with configDir as Pi's config folder. What Pi prints is dropped: it can be a
// login.
func (p *piOnThisNode) run(ctx context.Context, configDir string, args ...string) error {
	path, err := p.installedPath(ctx)
	if err != nil {
		return err
	}
	var problems bytes.Buffer
	cmd := exec.CommandContext(ctx, path, args...)
	// PI_OFFLINE skips the version check and the downloads Pi does at start. Renewing still reaches
	// the vendor.
	cmd.Env = append(os.Environ(), "HOME="+p.agentHome, "PI_CODING_AGENT_DIR="+configDir, "PI_OFFLINE=1")
	cmd.Stderr = &problems
	if err := cmd.Run(); err != nil {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(problems.String()), "\n")
		return fmt.Errorf("%w: %s", err, firstLine)
	}
	return nil
}

// installedPath is where Pi is on this node, after installing it when it is nowhere.
func (p *piOnThisNode) installedPath(ctx context.Context) (string, error) {
	p.installing.Lock()
	defer p.installing.Unlock()
	inAgentHome := filepath.Join(p.agentHome, ".local", "bin", "pi")
	if onPath, err := exec.LookPath("pi"); err == nil {
		return onPath, nil
	}
	if info, err := os.Stat(inAgentHome); err == nil && info.Mode()&0o111 != 0 {
		return inAgentHome, nil
	}
	if err := os.MkdirAll(p.agentHome, 0o700); err != nil {
		return "", err
	}
	install := exec.CommandContext(ctx, "sh", "-c", session.PiInstallCommand())
	install.Env = append(os.Environ(), "HOME="+p.agentHome)
	if out, err := install.CombinedOutput(); err != nil {
		lastLine := strings.TrimSpace(string(out))
		if cut := strings.LastIndex(lastLine, "\n"); cut >= 0 {
			lastLine = lastLine[cut+1:]
		}
		return "", fmt.Errorf("install pi on this node: %w: %s", err, lastLine)
	}
	return inAgentHome, nil
}
