//go:build linux

package guestinit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/waltzofpearls/deepcove/internal/guestcfg"
	"github.com/waltzofpearls/deepcove/internal/keyproxy"
)

// reachKeyProxy sets the guest up for an agent to use the API keys the host keeps: the certificate to
// trust, the local port that leads to the host, and a hosts file that points the providers' names at
// that port. The guest's own hosts file is left alone, so only an agent started with the other one is
// sent to the host. That file comes last: it is what an agent's launch looks for, so it must not be
// there when the port is not.
func reachKeyProxy(proxy guestcfg.KeyProxy) error {
	if err := os.MkdirAll(filepath.Dir(keyproxy.GuestCAPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(keyproxy.GuestCAPath, []byte(proxy.CA), 0o644); err != nil {
		return err
	}
	if err := servePipeToHost(keyproxy.GuestPort, keyproxy.VSockPort); err != nil {
		return fmt.Errorf("the local port: %w", err)
	}
	hostsFile, err := os.ReadFile("/etc/hosts")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.WriteFile(keyproxy.GuestHostsPath, []byte(hostsWithProviders(string(hostsFile), proxy.Hosts)), 0o644)
}
