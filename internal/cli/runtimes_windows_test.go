package cli

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/config"
	"github.com/waltzofpearls/deepcove/internal/sandbox/openvmm"
	"github.com/waltzofpearls/deepcove/internal/session"
	"github.com/waltzofpearls/deepcove/internal/vmassets"
)

func writeStubFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("stub "+name), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeArtifact(t *testing.T, dataDir string, artifact vmassets.Artifact) {
	t.Helper()
	dir := filepath.Join(dataDir, "vm-artifacts", artifact.Name, artifact.Version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, artifact.File), []byte("BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func shortSocketFolder(t *testing.T) string {
	t.Helper()
	folder, err := os.MkdirTemp(os.Getenv("PUBLIC"), "ipc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	return folder
}

func TestNewVMRuntime(t *testing.T) {
	cases := []struct {
		name              string
		noHypervisor      bool
		noGuestInit       bool
		kernel            bool
		openVMM           bool
		socketFolderComma bool
		wantMissing       string
		wantDriver        bool
	}{
		{name: "the windows hypervisor platform is off", noHypervisor: true, wantMissing: session.MissingStartFailed},
		{name: "no guest init wins over nothing downloaded", noGuestInit: true, wantMissing: session.MissingGuestInit},
		{name: "nothing downloaded", wantMissing: session.MissingKernel},
		{name: "a kernel but no openvmm", kernel: true, wantMissing: session.MissingHostBinaries},
		{name: "a socket folder openvmm cannot be given", kernel: true, openVMM: true, socketFolderComma: true,
			wantMissing: session.MissingStartFailed},
		{name: "everything in place", kernel: true, openVMM: true, wantDriver: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{DataDir: dir, VMGuestInit: writeStubFile(t, dir, "init")}
			if tc.noGuestInit {
				cfg.VMGuestInit = filepath.Join(dir, "no-such-init")
			}
			if tc.kernel {
				cfg.VMKernel = writeStubFile(t, dir, "vmlinux")
			}
			if tc.openVMM {
				writeArtifact(t, dir, vmassets.OpenVMM(runtime.GOARCH))
			}

			hostCanRunVMs = func() error {
				if tc.noHypervisor {
					return errors.New("the windows hypervisor platform is off")
				}
				return nil
			}
			socketFolder := shortSocketFolder(t)
			vmSocketDir = func(string) (string, error) {
				if tc.socketFolderComma {
					return `C:\Users\ana,jr\ipc`, nil
				}
				return socketFolder, nil
			}
			t.Cleanup(func() {
				hostCanRunVMs = openvmm.RequireHypervisorPlatform
				vmSocketDir = ensureIPCDir
			})

			entry := newVMRuntime(runtimeDeps{
				svc:    &session.Service{},
				cfg:    cfg,
				logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			})

			if entry.name != session.RuntimeOpenVMM {
				t.Errorf("name %q, want %q", entry.name, session.RuntimeOpenVMM)
			}
			if entry.missing != tc.wantMissing {
				t.Errorf("missing %q, want %q", entry.missing, tc.wantMissing)
			}
			if (entry.driver != nil) != tc.wantDriver {
				t.Errorf("driver %v, want %v", entry.driver != nil, tc.wantDriver)
			}
			if entry.driver != nil {
				entry.cleanup()
			}
		})
	}
}
