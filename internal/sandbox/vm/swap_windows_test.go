package vm

import "testing"

func fileDiskBytes(t *testing.T, _ string) int64 {
	t.Helper()
	t.Skip("no block count on this platform")
	return 0
}
