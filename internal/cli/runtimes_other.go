//go:build !darwin && !linux && !windows

package cli

// newVMRuntime has nothing to build here: every VM runtime needs macOS, Linux or Windows.
func newVMRuntime(runtimeDeps) runtimeEntry {
	return runtimeEntry{}
}
