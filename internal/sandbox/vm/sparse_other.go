//go:build !windows

package vm

import "os"

func markSparse(*os.File) error {
	return nil
}
