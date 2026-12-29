package session

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const hostMemoryKeptBackMB = 4 << 10

type globalMemoryStatus struct {
	length              uint32
	memoryLoad          uint32
	totalPhysical       uint64
	availablePhysical   uint64
	totalPageFile       uint64
	availablePageFile   uint64
	totalVirtual        uint64
	availableVirtual    uint64
	availableExtVirtual uint64
}

func hostMemoryMB() int64 {
	status := globalMemoryStatus{length: uint32(unsafe.Sizeof(globalMemoryStatus{}))}
	read := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	if ok, _, _ := read.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return 0
	}
	return int64(status.totalPhysical >> 20) //nolint:gosec // physical memory in MB is nowhere near overflowing
}
