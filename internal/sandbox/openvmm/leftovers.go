package openvmm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SweepLeftovers removes the socket folders a previous deepcove left behind, and reports how many.
// Windows already stopped their VMs when that deepcove exited.
func (b Backend) SweepLeftovers() (int, error) {
	entries, err := os.ReadDir(b.IPCDir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("openvmm: read %s: %w", b.IPCDir, err)
	}
	removed := 0
	var removeErr error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := os.RemoveAll(filepath.Join(b.IPCDir, entry.Name())); err != nil {
			removeErr = errors.Join(removeErr, err)
			continue
		}
		removed++
	}
	return removed, removeErr
}
