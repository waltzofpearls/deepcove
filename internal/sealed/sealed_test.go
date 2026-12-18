package sealed

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func keyOf(t *testing.T, fill byte) *Key {
	t.Helper()
	key, err := NewKey(bytes.Repeat([]byte{fill}, keySize))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestKey_Open(t *testing.T) {
	key := keyOf(t, 1)
	stored, err := key.Seal("api-key/anthropic", "sk-ant-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, prefix) || strings.Contains(stored, "sk-ant-secret") {
		t.Fatalf("Seal = %q, want a sealed value without the secret in it", stored)
	}
	// One character in the middle, swapped for another: the last ones can carry bits that are not read.
	middle := len(prefix) + 10
	swapped := byte('A')
	if stored[middle] == swapped {
		swapped = 'B'
	}
	changed := stored[:middle] + string(swapped) + stored[middle+1:]
	again, _ := key.Seal("api-key/anthropic", "sk-ant-secret")
	if again == stored {
		t.Error("sealing the same value twice gave the same text, so equal secrets could be told apart")
	}
	cases := []struct {
		name    string
		key     *Key
		place   string
		stored  string
		want    string
		wantErr error
	}{
		{name: "the same key and place", key: key, place: "api-key/anthropic", stored: stored, want: "sk-ant-secret"},
		{name: "another machine's key", key: keyOf(t, 2), place: "api-key/anthropic", stored: stored, wantErr: ErrCannotOpen},
		{name: "moved to another place", key: key, place: "api-key/openai", stored: stored, wantErr: ErrCannotOpen},
		{name: "changed on disk", key: key, place: "api-key/anthropic", stored: changed, wantErr: ErrCannotOpen},
		{name: "cut short", key: key, place: "api-key/anthropic", stored: prefix + "AAAA", wantErr: ErrCannotOpen},
		{name: "not base64", key: key, place: "api-key/anthropic", stored: prefix + "!!!", wantErr: ErrCannotOpen},
		{name: "a value that was never sealed", key: key, place: "api-key/anthropic", stored: `"sk-ant-plain"`, wantErr: ErrCannotOpen},
		{name: "an empty value", key: key, place: "api-key/anthropic", stored: "", wantErr: ErrCannotOpen},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.key.Open(tc.place, tc.stored)
			if got != tc.want || !errors.Is(err, tc.wantErr) {
				t.Errorf("Open = %q, %v; want %q, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestLoadOrCreateKey(t *testing.T) {
	cases := []struct {
		name string
		// before is what the key file holds before the call, nil for no file.
		before  []byte
		wantErr bool
	}{
		{name: "no key yet makes one"},
		{name: "a key is kept", before: bytes.Repeat([]byte{9}, keySize)},
		{name: "a file cut short is an error and is left alone", before: []byte("half a key"), wantErr: true},
		{name: "a key with a line break added is an error and is left alone", before: append(bytes.Repeat([]byte{9}, keySize), 10), wantErr: true},
		{name: "an empty file is an error and is left alone", before: []byte{}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			path := filepath.Join(dataDir, keyFileName)
			if tc.before != nil {
				if err := os.WriteFile(path, tc.before, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			key, err := LoadOrCreateKey(dataDir)
			if (err != nil) != tc.wantErr {
				t.Fatalf("LoadOrCreateKey = %v, want an error: %v", err, tc.wantErr)
			}
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.before != nil && !bytes.Equal(after, tc.before) {
				t.Error("the key file was changed, want it left as it was")
			}
			if tc.wantErr {
				return
			}
			if len(after) != keySize {
				t.Fatalf("the key file holds %d bytes, want %d", len(after), keySize)
			}
			if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				t.Errorf("the key file's mode is %v, want only its owner to read it", info.Mode().Perm())
			}
			// The next start must open what this one sealed.
			stored, _ := key.Seal("place", "secret")
			next, err := LoadOrCreateKey(dataDir)
			if err != nil {
				t.Fatalf("the next LoadOrCreateKey: %v", err)
			}
			if got, err := next.Open("place", stored); got != "secret" || err != nil {
				t.Errorf("the next start opened %q, %v; want the secret", got, err)
			}
			if entries, _ := os.ReadDir(dataDir); len(entries) != 1 {
				t.Errorf("the data folder holds %d files, want only the key", len(entries))
			}
		})
	}
}

func TestLoadOrCreateKey_AKeyThatCannotBeReadIsAnError(t *testing.T) {
	// A folder where the file should be: it can be neither read nor replaced.
	dataDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dataDir, keyFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(dataDir); err == nil {
		t.Error("LoadOrCreateKey gave a key, want an error")
	}
}

func TestSyncFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot sync a folder")
	}
	if err := syncFolder(t.TempDir()); err != nil {
		t.Errorf("syncFolder on a folder = %v, want it synced", err)
	}
	if err := syncFolder(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("syncFolder on a folder that is not there worked, want the error passed on")
	}
}
