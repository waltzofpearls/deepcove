//go:build !windows

package vmproc

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

type processGroup struct {
	leaderPID int
}

func startInOwnGroup(cmd *exec.Cmd) (*processGroup, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &processGroup{leaderPID: cmd.Process.Pid}, nil
}

func (g *processGroup) askToStop() error {
	return g.signal(syscall.SIGTERM)
}

func (g *processGroup) kill() error {
	return g.signal(syscall.SIGKILL)
}

func (g *processGroup) release() {}

func (g *processGroup) signal(sig syscall.Signal) error {
	err := syscall.Kill(-g.leaderPID, sig)
	if err == nil || errors.Is(err, syscall.ESRCH) || errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
