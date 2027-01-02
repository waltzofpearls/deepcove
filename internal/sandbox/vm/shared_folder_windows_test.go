package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/sandbox"
)

func TestOpenSharedFolders_HeldFolderCannotBeSwapped(t *testing.T) {
	home := sandbox.ResolveSymlinks(t.TempDir())
	parent := filepath.Join(home, "parent")
	shared := filepath.Join(parent, "shared")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	typed := filepath.Join(home, "PARENT", "SHARED")
	opened, closeFolders, err := openSharedFolders([]Share{{HostPath: typed}}, sandbox.ShareRoots{Allowed: []string{home}})
	if err != nil {
		t.Fatal(err)
	}
	if opened[0].HostPath != shared {
		t.Errorf("the share's path is %s, want the held folder's own path %s", opened[0].HostPath, shared)
	}
	for _, folder := range []string{shared, parent} {
		if err := os.Rename(folder, folder+"-moved"); err == nil {
			t.Errorf("%s was renamed while the share was held", folder)
		}
	}
	saved := filepath.Join(shared, "saved.txt")
	if err := os.WriteFile(saved+".tmp", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved+".tmp", saved); err != nil {
		t.Errorf("a file inside the folder could not be saved by rename while the share was held: %v", err)
	}
	closeFolders()
	if err := os.Rename(parent, parent+"-moved"); err != nil {
		t.Errorf("rename after the share was let go: %v", err)
	}
}

func TestOpenSharedFolders_ChecksParentsByTheirExactNames(t *testing.T) {
	home := sandbox.ResolveSymlinks(t.TempDir())
	allowed := filepath.Join(home, "project")
	lookalike := `\\?\` + allowed + " "
	shared := lookalike + `\code`
	for _, dir := range []string{filepath.Join(allowed, "code"), shared} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name        string
		shared      string
		wantRefused bool
	}{
		{name: "under a parent whose name only looks like the allowed one", shared: shared, wantRefused: true},
		{name: "under the allowed parent, typed in the same long form", shared: `\\?\` + allowed + `\code`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, closeFolders, err := openSharedFolders([]Share{{HostPath: tc.shared}}, sandbox.ShareRoots{Allowed: []string{allowed}})
			defer closeFolders()
			if (err != nil) != tc.wantRefused {
				t.Errorf("sharing %q: got error %v, want refused: %v", tc.shared, err, tc.wantRefused)
			}
		})
	}
}

func TestOpenSharedFolders_RefusesAFolderHoldingDeepcovesFilesReachedThroughAJunction(t *testing.T) {
	home := sandbox.ResolveSymlinks(t.TempDir())
	project := filepath.Join(home, "project")
	storage := filepath.Join(project, "storage")
	if err := os.MkdirAll(filepath.Join(storage, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	redirect := filepath.Join(home, "redirect")
	makeFolderLink(t, storage, redirect)
	roots := sandbox.ShareRoots{Allowed: []string{home}, Refused: []string{filepath.Join(redirect, "data")}}

	_, closeFolders, err := openSharedFolders([]Share{{HostPath: project}}, roots)
	defer closeFolders()
	if err == nil || !strings.Contains(err.Error(), "holds deepcove's own files") {
		t.Errorf("sharing %s: got %v, want it refused for holding deepcove's own files", project, err)
	}
}
