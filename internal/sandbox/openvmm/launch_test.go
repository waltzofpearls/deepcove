package openvmm

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/waltzofpearls/deepcove/internal/sandbox/vm"
)

const (
	standInModeEnv          = "OPENVMM_TEST_STAND_IN"
	standInServes           = "serves"
	standInExitsAtOnce      = "exits-at-once"
	standInConsoleIsNotOpen = "console-is-not-open"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(standInModeEnv); mode != "" {
		standInForOpenVMM(mode)
	}
	os.Exit(m.Run())
}

func standInForOpenVMM(mode string) {
	if mode == standInExitsAtOnce {
		_, _ = os.Stderr.WriteString("bad configuration\n")
		os.Exit(2)
	}
	var vsockPath, consolePath string
	for index, arg := range os.Args {
		if arg == "--virtio-vsock-path" {
			vsockPath = os.Args[index+1]
		}
		if listen, found := strings.CutPrefix(arg, "listen="); found {
			consolePath = listen
		}
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := net.Listen("unix", vsockPath); err != nil {
		os.Exit(3)
	}
	if mode == standInConsoleIsNotOpen {
		if err := os.WriteFile(consolePath, nil, 0o600); err != nil {
			os.Exit(4)
		}
	} else if _, err := net.Listen("unix", consolePath); err != nil {
		os.Exit(5)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	if runtime.GOOS != "windows" {
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func socketFolder(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp("/tmp", "ovm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func standIn(t *testing.T, mode string) string {
	t.Helper()
	t.Setenv(standInModeEnv, mode)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return self
}

func TestLaunch(t *testing.T) {
	cases := []struct {
		name    string
		mode    string
		wantErr bool
	}{
		{name: "sockets that appear late", mode: standInServes},
		{name: "a vmm that exits at once", mode: standInExitsAtOnce, wantErr: true},
		{name: "a console that cannot be connected to", mode: standInConsoleIsNotOpen, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := socketFolder(t)
			sockets := paths{
				vsock:   filepath.Join(dir, vsockSocket),
				console: filepath.Join(dir, consoleSocket),
				log:     filepath.Join(dir, "openvmm.log"),
			}
			started := time.Now()
			proc, err := launch(standIn(t, tc.mode), vm.Spec{KernelPath: "vmlinux", CPUCount: 1, MemoryBytes: 1 << 30}, sockets)
			if (err != nil) != tc.wantErr {
				t.Fatalf("launch = %v, want an error: %v", err, tc.wantErr)
			}
			if tc.wantErr {
				if waited := time.Since(started); waited >= readyWait {
					t.Errorf("the failure took %s, want it reported before the %s wait runs out", waited, readyWait)
				}
				return
			}
			if !proc.Running() || proc.Console() == nil {
				t.Errorf("running = %v, console = %v, want a running vmm with a console", proc.Running(), proc.Console())
			}
			if err := proc.Stop(); err != nil {
				t.Errorf("Stop = %v", err)
			}
			if proc.Running() {
				t.Error("the vmm is still running after Stop")
			}
			if err := proc.Stop(); err != nil {
				t.Errorf("a second Stop = %v, want nil", err)
			}
		})
	}
}

func TestBackend_Boot_RemovesItsFolderWhenTheVMMFails(t *testing.T) {
	root := socketFolder(t)
	backend := Backend{OpenVMM: standIn(t, standInExitsAtOnce), IPCDir: root}
	if _, err := backend.Boot(vm.Spec{KernelPath: "vmlinux", CPUCount: 1, MemoryBytes: 1 << 30}); err == nil {
		t.Fatal("Boot = nil, want an error")
	}
	left, err := os.ReadDir(root)
	if err != nil || len(left) != 0 {
		t.Errorf("the socket root holds %v, %v, want nothing left behind", left, err)
	}
}

func TestMachine_Stop_Twice(t *testing.T) {
	root := socketFolder(t)
	guest, err := Backend{OpenVMM: standIn(t, standInServes), IPCDir: root}.Boot(
		vm.Spec{KernelPath: "vmlinux", CPUCount: 1, MemoryBytes: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []string{"the first Stop", "a second Stop"} {
		if err := guest.Stop(); err != nil {
			t.Errorf("%s = %v, want nil", attempt, err)
		}
	}
	left, err := os.ReadDir(root)
	if err != nil || len(left) != 0 {
		t.Errorf("the socket root holds %v, %v, want nothing left behind", left, err)
	}
}
