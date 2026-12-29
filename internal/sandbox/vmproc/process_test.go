package vmproc

import (
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"
)

const (
	helperModeEnv      = "VMPROC_TEST_HELPER"
	helperPIDFileEnv   = "VMPROC_TEST_GRANDCHILD_PID_FILE"
	helperPolite       = "polite"
	helperStubborn     = "stubborn"
	helperGrandchild   = "grandchild"
	helperExitsAtOnce  = "exits-at-once"
	grandchildLifetime = time.Minute
)

func TestMain(m *testing.M) {
	switch os.Getenv(helperModeEnv) {
	case helperPolite:
		startGrandchild()
		_, _ = io.Copy(io.Discard, os.Stdin)
		if runtime.GOOS != "windows" {
			time.Sleep(grandchildLifetime)
		}
		os.Exit(0)
	case helperStubborn:
		signal.Ignore(syscall.SIGTERM)
		startGrandchild()
		time.Sleep(grandchildLifetime)
		os.Exit(0)
	case helperGrandchild:
		time.Sleep(grandchildLifetime)
		os.Exit(0)
	case helperExitsAtOnce:
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func startGrandchild() {
	self, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	grandchild := exec.Command(self)
	grandchild.Env = append(os.Environ(), helperModeEnv+"="+helperGrandchild)
	if err := grandchild.Start(); err != nil {
		os.Exit(3)
	}
	pid := strconv.Itoa(grandchild.Process.Pid)
	if err := os.WriteFile(os.Getenv(helperPIDFileEnv), []byte(pid), 0o600); err != nil {
		os.Exit(4)
	}
}

func TestProcess_Stop(t *testing.T) {
	cases := []struct {
		name string
		mode string
	}{
		{name: "a process that stops when asked", mode: helperPolite},
		{name: "a process that ignores being asked", mode: helperStubborn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
			t.Setenv(helperModeEnv, tc.mode)
			t.Setenv(helperPIDFileEnv, pidFile)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			process, err := Start("the helper", self, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := process.WaitForFile(pidFile, 10*time.Second); err != nil {
				_ = process.Stop()
				t.Fatal(err)
			}
			grandchildPID := readPID(t, pidFile)

			if err := process.Stop(); err != nil {
				t.Fatalf("Stop = %v", err)
			}
			if process.Running() {
				t.Error("the process is still running after Stop")
			}
			if !goneWithin(grandchildPID, 5*time.Second) {
				t.Errorf("the process it started, %d, outlived Stop", grandchildPID)
			}
		})
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		body, err := os.ReadFile(path)
		if pid, convErr := strconv.Atoi(string(body)); err == nil && convErr == nil {
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("no pid in %s: %q, %v", path, body, err)
		}
		time.Sleep(pollEvery)
	}
}

func goneWithin(pid int, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for processIsAlive(pid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(pollEvery)
	}
	return true
}

func TestProcess_Stop_AfterItExitedOnItsOwn(t *testing.T) {
	t.Setenv(helperModeEnv, helperExitsAtOnce)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	process, err := Start("the helper", self, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := process.WaitStopped(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := process.group.askToStop(); err != nil {
		t.Errorf("asking a process that already exited to stop = %v, want nil", err)
	}
	if err := process.Stop(); err != nil {
		t.Errorf("Stop = %v, want nil", err)
	}
}
