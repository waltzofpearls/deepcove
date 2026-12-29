package openvmm

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/sandbox"
	"github.com/waltzofpearls/deepcove/internal/sandbox/vm"
)

func TestCheckSpec(t *testing.T) {
	cases := []struct {
		name    string
		spec    vm.Spec
		wantErr error
	}{
		{
			name: "plain paths and a writable shared folder",
			spec: vm.Spec{
				KernelPath: `C:\k\vmlinux`,
				BaseImage:  `C:\i\base.ext4`,
				Shares:     []vm.Share{{Tag: "share0", HostPath: `C:\Users\ana\code`}},
			},
		},
		{
			name:    "a read only shared folder",
			spec:    vm.Spec{Shares: []vm.Share{{Tag: "share0", HostPath: `C:\docs`, ReadOnly: true}}},
			wantErr: sandbox.ErrNotSupported,
		},
		{
			name:    "a comma in a shared folder",
			spec:    vm.Spec{Shares: []vm.Share{{Tag: "share0", HostPath: `C:\a,b`}}},
			wantErr: sandbox.ErrNotSupported,
		},
		{
			name:    "a comma in a disk path",
			spec:    vm.Spec{ScratchImage: `C:\Users\ana,jr\home.img`},
			wantErr: sandbox.ErrNotSupported,
		},
		{
			name:    "a semicolon in a disk path",
			spec:    vm.Spec{BaseImage: `C:\data;old\base.ext4`},
			wantErr: sandbox.ErrNotSupported,
		},
		{
			name: "a semicolon in a shared folder",
			spec: vm.Spec{Shares: []vm.Share{{Tag: "share0", HostPath: `C:\code;old`}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkSpec(tc.spec); !errors.Is(err, tc.wantErr) {
				t.Errorf("checkSpec = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestBackend_Boot(t *testing.T) {
	cases := []struct {
		name    string
		backend Backend
	}{
		{name: "no openvmm configured", backend: Backend{IPCDir: t.TempDir()}},
		{name: "no ipc directory configured", backend: Backend{OpenVMM: "openvmm.exe"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.backend.Boot(vm.Spec{}); !errors.Is(err, sandbox.ErrNotSupported) {
				t.Errorf("Boot = %v, want %v", err, sandbox.ErrNotSupported)
			}
		})
	}
}

func TestBackend_SweepLeftovers(t *testing.T) {
	cases := []struct {
		name        string
		folders     []string
		files       []string
		missingRoot bool
		wantRemoved int
	}{
		{name: "nothing was ever started", missingRoot: true},
		{name: "an empty root"},
		{name: "two vms left behind and a stray file", folders: []string{"1a2b3c4d", "5e6f7a8b"},
			files: []string{"note.txt"}, wantRemoved: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "vm")
			if !tc.missingRoot {
				if err := os.MkdirAll(root, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, folder := range tc.folders {
				if err := os.MkdirAll(filepath.Join(root, folder, "nested"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, file := range tc.files {
				if err := os.WriteFile(filepath.Join(root, file), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			removed, err := Backend{IPCDir: root}.SweepLeftovers()
			if err != nil || removed != tc.wantRemoved {
				t.Fatalf("SweepLeftovers = %d, %v, want %d, nil", removed, err, tc.wantRemoved)
			}
			for _, folder := range tc.folders {
				if _, err := os.Stat(filepath.Join(root, folder)); !os.IsNotExist(err) {
					t.Errorf("%s is still there: %v", folder, err)
				}
			}
			for _, file := range tc.files {
				if _, err := os.Stat(filepath.Join(root, file)); err != nil {
					t.Errorf("%s was removed: %v", file, err)
				}
			}
		})
	}
}

func TestBackend_RequireUsableSocketPaths(t *testing.T) {
	cases := []struct {
		name    string
		ipcDir  string
		wantErr bool
	}{
		{name: "a short plain folder", ipcDir: `C:\Users\ana\AppData\Local\deepcove\ipc-1a2b3c4d\vm`},
		{name: "a comma in the folder", ipcDir: `C:\Users\ana,jr\AppData\Local\deepcove\ipc-1a2b3c4d\vm`, wantErr: true},
		{name: "an equals sign in the folder", ipcDir: `C:\cache=a\deepcove\ipc-1a2b3c4d\vm`, wantErr: true},
		{name: "a folder too long for a socket path",
			ipcDir: `C:\Users\firstname.lastname.CORPDOMAIN-0123456789\AppData\Local\deepcove\ipc-1a2b3c4d\vm`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Backend{IPCDir: tc.ipcDir}.RequireUsableSocketPaths()
			if (err != nil) != tc.wantErr {
				t.Errorf("RequireUsableSocketPaths = %v, want an error: %v", err, tc.wantErr)
			}
		})
	}
}
