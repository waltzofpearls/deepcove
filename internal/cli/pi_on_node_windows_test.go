package cli

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/session"
)

func TestUnzipWithoutTopFolder(t *testing.T) {
	cases := []struct {
		name      string
		entries   map[string]string
		wantFiles map[string]string
		wantErr   bool
	}{
		{
			name:      "the top folder is dropped",
			entries:   map[string]string{"node-v1/node.exe": "program", "node-v1/node_modules/npm/bin/npm-cli.js": "npm"},
			wantFiles: map[string]string{"node.exe": "program", `node_modules\npm\bin\npm-cli.js`: "npm"},
		},
		{
			name:      "a file beside the top folder is left out",
			entries:   map[string]string{"README.md": "stray", "node-v1/node.exe": "program"},
			wantFiles: map[string]string{"node.exe": "program"},
		},
		{
			name:    "an entry that climbs out is refused",
			entries: map[string]string{"node-v1/../../escaped.txt": "out"},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "node.zip")
			file, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			writer := zip.NewWriter(file)
			for name, body := range tc.entries {
				entry, err := writer.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := entry.Write([]byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}

			dest := filepath.Join(dir, "node")
			err = unzipWithoutTopFolder(archive, dest)
			if (err != nil) != tc.wantErr {
				t.Fatalf("unzipWithoutTopFolder = %v, want an error: %v", err, tc.wantErr)
			}
			for name, want := range tc.wantFiles {
				body, err := os.ReadFile(filepath.Join(dest, name))
				if err != nil || string(body) != want {
					t.Errorf("%s holds %q, %v, want %q", name, body, err, want)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "escaped.txt")); err == nil {
				t.Error("a file was written outside the folder")
			}
			if _, err := os.Stat(filepath.Join(dest, "README.md")); err == nil {
				t.Error("the stray file was unpacked")
			}
		})
	}
}

func TestInstalledPi(t *testing.T) {
	cases := []struct {
		name          string
		markedVersion string
		want          bool
	}{
		{name: "nothing installed yet"},
		{name: "an install that finished", markedVersion: session.PiVersion, want: true},
		{name: "an older pi", markedVersion: "0.0.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.markedVersion != "" {
				if err := os.MkdirAll(piInstallDir(home), 0o700); err != nil {
					t.Fatal(err)
				}
				marker := filepath.Join(piInstallDir(home), piInstalledMarker)
				if err := os.WriteFile(marker, []byte(tc.markedVersion), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			program, leadingArgs, installed := installedPi(home)
			if installed != tc.want {
				t.Fatalf("installed = %v, want %v", installed, tc.want)
			}
			if installed && (program != piNodeProgram(home) || len(leadingArgs) != 1) {
				t.Errorf("program = %q with %q, want node and pi's cli", program, leadingArgs)
			}
		})
	}
}

func TestUnpackNode(t *testing.T) {
	cases := []struct {
		name     string
		entries  map[string]string
		wantNode bool
	}{
		{name: "a whole archive", entries: map[string]string{"node-v1/node.exe": "program"}, wantNode: true},
		{name: "an archive that fails part way", entries: map[string]string{"node-v1/../../escaped.txt": "out"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			nodeDir := filepath.Join(dir, "node")
			leftover := filepath.Join(nodeDir, "node.exe")
			if err := os.MkdirAll(nodeDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(leftover, []byte("from an install that was cut short"), 0o600); err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(dir, "node.zip")
			file, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			writer := zip.NewWriter(file)
			for name, body := range tc.entries {
				entry, err := writer.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := entry.Write([]byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}

			err = unpackNode(archive, nodeDir)
			if (err == nil) != tc.wantNode {
				t.Fatalf("unpackNode = %v, want it to succeed: %v", err, tc.wantNode)
			}
			body, readErr := os.ReadFile(leftover)
			if tc.wantNode && (readErr != nil || string(body) != "program") {
				t.Errorf("node.exe holds %q, %v, want the new program", body, readErr)
			}
			if !tc.wantNode && readErr == nil {
				t.Errorf("node.exe is still there after a failed unpack, holding %q", body)
			}
		})
	}
}
