package cli

import (
	"fmt"
	"os"
	"path/filepath"
)

func ensureIPCDir(dataDir string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no place to put deepcove's sockets: %w", err)
	}
	dir := filepath.Join(cache, "deepcove", "ipc-"+shortHash(dataDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("no place to put deepcove's sockets: %w", err)
	}
	return dir, nil
}
