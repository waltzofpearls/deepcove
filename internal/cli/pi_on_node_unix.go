//go:build !windows

package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/waltzofpearls/deepcove/internal/sandbox/sandboxless"
	"github.com/waltzofpearls/deepcove/internal/session"
)

func installPi(ctx context.Context, home string) (string, error) {
	// The installer a session with no sandbox uses: it stops everything it started when ctx ends.
	return sandboxless.RunInstall(ctx, home, session.PiInstallCommand())
}

func piOnPath() (string, []string, bool) {
	onPath, err := exec.LookPath("pi")
	return onPath, nil, err == nil
}

func installedPi(home string) (string, []string, bool) {
	installed := filepath.Join(home, ".local", "bin", "pi")
	info, err := os.Stat(installed)
	return installed, nil, err == nil && info.Mode()&0o111 != 0
}

func piHomeEnv(home string) []string {
	return []string{"HOME=" + home}
}
