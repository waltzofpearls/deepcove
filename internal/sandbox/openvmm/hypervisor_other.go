//go:build !windows

package openvmm

import (
	"fmt"

	"github.com/waltzofpearls/deepcove/internal/sandbox"
)

// RequireHypervisorPlatform reports that only Windows has the Windows Hypervisor Platform.
func RequireHypervisorPlatform() error {
	return fmt.Errorf("openvmm: the Windows Hypervisor Platform needs Windows: %w", sandbox.ErrUnavailable)
}

// HostIsX64 reports false, because only Windows runs OpenVMM here.
func HostIsX64() bool {
	return false
}
