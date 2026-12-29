package openvmm

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/waltzofpearls/deepcove/internal/sandbox"
)

const (
	capabilityHypervisorPresent = 0
	machineAMD64                = 0x8664
)

// RequireHypervisorPlatform reports whether the Windows Hypervisor Platform feature is on.
func RequireHypervisorPlatform() error {
	library := windows.NewLazySystemDLL("WinHvPlatform.dll")
	getCapability := library.NewProc("WHvGetCapability")
	if err := getCapability.Find(); err != nil {
		return fmt.Errorf("openvmm: the Windows Hypervisor Platform feature is off: %w", sandbox.ErrUnavailable)
	}
	var present, written uint32
	result, _, _ := getCapability.Call(capabilityHypervisorPresent,
		uintptr(unsafe.Pointer(&present)), unsafe.Sizeof(present), uintptr(unsafe.Pointer(&written)))
	if int32(result) < 0 || present == 0 {
		return fmt.Errorf("openvmm: the Windows hypervisor is not running: %w", sandbox.ErrUnavailable)
	}
	return nil
}

// HostIsX64 reports whether the machine itself is x64, which an x64 program on Windows on ARM is not.
func HostIsX64() bool {
	var processMachine, nativeMachine uint16
	if err := windows.IsWow64Process2(windows.CurrentProcess(), &processMachine, &nativeMachine); err != nil {
		return true
	}
	return nativeMachine == machineAMD64
}
