//go:build windows

package cli

import (
	"context"
	"log/slog"
)

// piRunner is nil on Windows, which has no runtime that shares a login.
func piRunner(context.Context, string, *slog.Logger) func(ctx context.Context, configDir string, args ...string) error {
	return nil
}
