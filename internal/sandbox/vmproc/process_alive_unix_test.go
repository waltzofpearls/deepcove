//go:build !windows

package vmproc

import "syscall"

func processIsAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
