package vmproc

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	killTimeout = 5 * time.Second
	pollEvery   = 20 * time.Millisecond
)

// Process is a supervised host process: a VM, or a helper it needs.
type Process struct {
	name    string
	cmd     *exec.Cmd
	group   *processGroup
	exited  chan struct{}
	waitErr error
}

// Start runs binary and reaps it in the background.
func Start(name, binary string, argv []string) (*Process, error) {
	return StartIn(name, binary, "", argv)
}

// StartIn is Start with the process started in workDir. Empty keeps deepcove's own.
func StartIn(name, binary, workDir string, argv []string) (*Process, error) {
	cmd := exec.Command(binary, argv...)
	cmd.Dir = workDir
	// The process's own diagnostics, which are not the guest console.
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	group, err := startInOwnGroup(cmd)
	if err != nil {
		return nil, fmt.Errorf("vmproc: start %s: %w", CommandLine(binary, argv), err)
	}
	process := &Process{name: name, cmd: cmd, group: group, exited: make(chan struct{})}
	go func() {
		process.waitErr = cmd.Wait()
		group.release()
		close(process.exited)
	}()
	return process, nil
}

// Name is what the process is, for messages.
func (c *Process) Name() string { return c.name }

func (c *Process) Running() bool {
	select {
	case <-c.exited:
		return false
	default:
		return true
	}
}

// WaitStopped waits for the process to exit.
func (c *Process) WaitStopped(timeout time.Duration) error {
	select {
	case <-c.exited:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("vmproc: %s did not exit within %s", c.name, timeout)
	}
}

// Stop asks the process group to stop, then kills it if it will not go.
func (c *Process) Stop() error {
	if !c.Running() {
		return nil
	}
	if err := c.group.askToStop(); err != nil {
		return err
	}
	if err := c.WaitStopped(killTimeout); err == nil {
		return nil
	}
	if err := c.group.kill(); err != nil {
		return err
	}
	return c.WaitStopped(killTimeout)
}

// WaitForFile blocks until path exists, the process exits, or the wait runs out.
func (c *Process) WaitForFile(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		select {
		case <-c.exited:
			return fmt.Errorf("vmproc: %s exited before it was ready: %w", c.name, c.waitErr)
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("vmproc: %s did not create %s within %s", c.name, path, timeout)
		}
		time.Sleep(pollEvery)
	}
}

// CommandLine is what a failing launch prints, so the command can be run by hand.
func CommandLine(binary string, argv []string) string {
	quoted := make([]string, 0, len(argv))
	for _, arg := range argv {
		if strings.ContainsAny(arg, " \t") {
			arg = strconv.Quote(arg)
		}
		quoted = append(quoted, arg)
	}
	return binary + " " + strings.Join(quoted, " ")
}
