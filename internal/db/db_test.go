package db

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpen_ClosesTheDataFolderAndTheDatabaseToOthers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no owner, group and other permissions")
	}
	cases := []struct {
		name string
		// folderBefore is the mode of a data folder an earlier version made, 0 for none yet.
		folderBefore os.FileMode
	}{
		{name: "a new data folder is made owner only"},
		{name: "a data folder an earlier version left open is closed", folderBefore: 0o755},
		{name: "a data folder that is already closed stays as it is", folderBefore: 0o700},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "deepcove")
			if tc.folderBefore != 0 {
				if err := os.Mkdir(dataDir, 0o700); err != nil {
					t.Fatal(err)
				}
				// An earlier version's database, readable by everyone, in a folder with the mode under test.
				earlier, err := Open(dataDir)
				if err != nil {
					t.Fatalf("the earlier Open: %v", err)
				}
				_ = earlier.Close()
				if err := os.Chmod(filepath.Join(dataDir, dbFilename), 0o664); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dataDir, tc.folderBefore); err != nil {
					t.Fatal(err)
				}
			}
			database, err := Open(dataDir)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer func() { _ = database.Close() }()
			wantModes := map[string]os.FileMode{dataDir: 0o700, filepath.Join(dataDir, dbFilename): 0o600}
			for path, want := range wantModes {
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != want {
					t.Errorf("%s: mode %v, %v; want %v", path, info.Mode().Perm(), err, want)
				}
			}
			if open := OpenToOthers(dataDir); open != "" {
				t.Errorf("OpenToOthers = %q, want nothing open", open)
			}
		})
	}
}

func TestOpenToOthers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no owner, group and other permissions")
	}
	cases := []struct {
		name         string
		folderMode   os.FileMode
		databaseMode os.FileMode
		// want is the file name that is open, "." for the folder, empty for none.
		want string
	}{
		{name: "both closed", folderMode: 0o700, databaseMode: 0o600},
		{name: "the folder is open", folderMode: 0o755, databaseMode: 0o600, want: "."},
		{name: "only the database is open", folderMode: 0o700, databaseMode: 0o644, want: dbFilename},
		{name: "no database yet", folderMode: 0o700},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "deepcove")
			if err := os.Mkdir(dataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.databaseMode != 0 {
				path := filepath.Join(dataDir, dbFilename)
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tc.databaseMode); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(dataDir, tc.folderMode); err != nil {
				t.Fatal(err)
			}
			want := ""
			if tc.want != "" {
				want = filepath.Join(dataDir, tc.want)
			}
			if got := OpenToOthers(dataDir); got != want {
				t.Errorf("OpenToOthers = %q, want %q", got, want)
			}
		})
	}
}
