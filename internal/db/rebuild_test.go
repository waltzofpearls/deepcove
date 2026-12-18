package db

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const leftover = "sk-ant-LEFTOVER-IN-THE-CLEAR"

// databaseWithLeftover makes a migrated database that once held leftover in a row and no longer does.
func databaseWithLeftover(t *testing.T) string {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "deepcove")
	database, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(database); err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`INSERT INTO settings (key, value) VALUES ('api-key/anthropic', '` + leftover + `')`,
		`INSERT INTO settings (key, value) VALUES ('llm_proxy_url', 'http://proxy:9000')`,
		`CHECKPOINT`,
		`UPDATE settings SET value = 'sealed:v1:AAAA' WHERE key = 'api-key/anthropic'`,
	}
	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	return dataDir
}

// filesHolding names the files in dataDir that hold text.
func filesHolding(t *testing.T, dataDir, text string) []string {
	t.Helper()
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	var holding []string
	for _, entry := range entries {
		body, err := os.ReadFile(filepath.Join(dataDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(body, []byte(text)) {
			holding = append(holding, entry.Name())
		}
	}
	return holding
}

func settingsIn(t *testing.T, dataDir string) map[string]string {
	t.Helper()
	database, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	rows, err := database.Query(`SELECT key, value FROM settings`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	settings := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		settings[key] = value
	}
	return settings
}

func TestRebuild(t *testing.T) {
	dataDir := databaseWithLeftover(t)
	// If this stops holding, DuckDB began clearing old bytes itself and the rebuild is no longer needed.
	if holding := filesHolding(t, dataDir, leftover); len(holding) == 0 {
		t.Fatal("the old value is already gone from the file before any rebuild")
	}

	if err := Rebuild(context.Background(), dataDir); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	if holding := filesHolding(t, dataDir, leftover); len(holding) != 0 {
		t.Errorf("the old value is still in %v", holding)
	}
	entries, _ := os.ReadDir(dataDir)
	if len(entries) != 1 || entries[0].Name() != dbFilename {
		t.Errorf("the data folder holds %v, want only the database: no backup, no fresh file", entries)
	}
	if info, _ := os.Stat(filepath.Join(dataDir, dbFilename)); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the rebuilt database's mode is %v, want only its owner to read it", info.Mode().Perm())
	}
	want := map[string]string{"api-key/anthropic": "sealed:v1:AAAA", "llm_proxy_url": "http://proxy:9000"}
	if got := settingsIn(t, dataDir); len(got) != len(want) || got["api-key/anthropic"] != want["api-key/anthropic"] || got["llm_proxy_url"] != want["llm_proxy_url"] {
		t.Errorf("settings after the rebuild = %v, want %v", got, want)
	}
	// The rebuilt database is still one deepcove can start on: every migration is recorded, and a
	// unique key still refuses a second row.
	database, err := Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	if err := Migrate(database); err != nil {
		t.Errorf("Migrate on the rebuilt database: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO settings (key, value) VALUES ('llm_proxy_url', 'again')`); err == nil {
		t.Error("the rebuilt settings table took a second row for one key, so its primary key was lost")
	}
}

func TestSameContent(t *testing.T) {
	cases := []struct {
		name string
		// change is run on the copy before the two are compared.
		change  string
		wantErr bool
	}{
		{name: "an untouched copy", change: `SELECT 1`},
		{name: "a row with another value", change: `UPDATE copied.settings SET value = 'other' WHERE key = 'llm_proxy_url'`, wantErr: true},
		{name: "a row missing", change: `DELETE FROM copied.settings WHERE key = 'llm_proxy_url'`, wantErr: true},
		{name: "a row too many", change: `INSERT INTO copied.settings (key, value) VALUES ('extra', 'x')`, wantErr: true},
		{name: "a table missing", change: `DROP TABLE copied.settings`, wantErr: true},
		{name: "another set of indexes", change: `CREATE INDEX extra ON copied.settings (value)`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dataDir := databaseWithLeftover(t)
			database, err := sql.Open("duckdb", filepath.Join(dataDir, dbFilename))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = database.Close() }()
			conn, err := database.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			statements := []string{
				`ATTACH '` + filepath.Join(dataDir, "copy.duckdb") + `' AS copied`,
				`COPY FROM DATABASE deepcove TO copied`,
				tc.change,
			}
			for _, statement := range statements {
				if _, err := conn.ExecContext(ctx, statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}
			if err := sameContent(ctx, conn, "deepcove", "copied"); (err != nil) != tc.wantErr {
				t.Errorf("sameContent = %v, want an error: %v", err, tc.wantErr)
			}
		})
	}
}

func TestRebuild_LeavesTheOriginalWhenItCannotFinish(t *testing.T) {
	cases := []struct {
		name string
		// block makes the rebuild fail, given the data folder.
		block func(t *testing.T, dataDir string)
	}{
		{
			name: "a backup from an earlier rebuild is still there",
			block: func(t *testing.T, dataDir string) {
				if err := os.WriteFile(filepath.Join(dataDir, dbFilename+".backup"), []byte("earlier"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "the fresh file cannot be written",
			block: func(t *testing.T, dataDir string) {
				// A folder with something in it, where the fresh file should go.
				if err := os.MkdirAll(filepath.Join(dataDir, dbFilename+".rebuilt", "in-the-way"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := databaseWithLeftover(t)
			tc.block(t, dataDir)
			before, err := os.ReadFile(filepath.Join(dataDir, dbFilename))
			if err != nil {
				t.Fatal(err)
			}
			if err := Rebuild(context.Background(), dataDir); err == nil {
				t.Fatal("Rebuild worked, want an error")
			}
			after, err := os.ReadFile(filepath.Join(dataDir, dbFilename))
			if err != nil || !bytes.Equal(before, after) {
				t.Errorf("the original database changed (%v), want it left exactly as it was", err)
			}
		})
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

// holdDatabaseEnv names a database for TestHoldDatabase to open, as a deepcove that starts opens its own.
const holdDatabaseEnv = "DEEPCOVE_TEST_HOLD_DATABASE"

// TestHoldDatabase is not a test. TestRebuild_KeepsOtherProcessesOutUntilTheSwap runs it in a second
// process, since a lock on a database only counts against another process. It writes a row and holds
// the database until its input closes.
func TestHoldDatabase(t *testing.T) {
	path := os.Getenv(holdDatabaseEnv)
	if path == "" {
		t.Skip("only run by another test")
	}
	database, err := sql.Open("duckdb", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	if _, err := database.Exec(`INSERT INTO settings (key, value) VALUES ('written-by-another-process', 'x')`); err != nil {
		t.Fatal(err)
	}
	fmt.Println("holding")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// anotherProcess runs TestHoldDatabase on the database at path, in a second process.
func anotherProcess(path string) *exec.Cmd {
	other := exec.Command(os.Args[0], "-test.run=^TestHoldDatabase$")
	other.Env = append(os.Environ(), holdDatabaseEnv+"="+path)
	return other
}

// holdFromAnotherProcess has a second process open the database at path, write its row and hold the
// database until stop is called. It reports whether the process got that far.
func holdFromAnotherProcess(t *testing.T, path string) (isHolding bool, stop func()) {
	t.Helper()
	other := anotherProcess(path)
	input, err := other.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(output)
	for lines.Scan() && lines.Text() != "holding" {
	}
	return lines.Text() == "holding", func() {
		_ = input.Close()
		_ = other.Wait()
	}
}

func TestRebuild_KeepsOtherProcessesOutUntilTheSwap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot replace a file that is open, so the lock is given up before the swap")
	}
	ctx := context.Background()
	dataDir := databaseWithLeftover(t)
	path := filepath.Join(dataDir, dbFilename)
	fresh, backup := path+".rebuilt", path+".backup"

	unlock, err := copyAndCheck(ctx, path, fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	// A deepcove that starts between the copy and the swap would write to the original and lose it all.
	if output, err := anotherProcess(path).CombinedOutput(); err == nil || !strings.Contains(string(output), "lock") {
		t.Fatalf("another process opened the original before the swap (%v): %s", err, output)
	}
	if err := swapIn(dataDir, path, fresh, backup); err != nil {
		t.Fatalf("swapIn: %v", err)
	}

	// One that starts after the swap gets the fresh file, and keeps what it writes while the rebuild
	// lets go of the original.
	isHolding, stop := holdFromAnotherProcess(t, path)
	unlock()
	stop()
	if !isHolding {
		t.Fatal("a process that started after the swap could not open the database")
	}
	if _, found := settingsIn(t, dataDir)["written-by-another-process"]; !found {
		t.Error("the row written after the swap is gone, want it kept")
	}
	if holding := filesHolding(t, dataDir, leftover); len(holding) != 0 {
		t.Errorf("the old value is still in %v", holding)
	}
	if entries, _ := os.ReadDir(dataDir); len(entries) != 1 {
		t.Errorf("the data folder holds %d files, want only the database", len(entries))
	}
}

func TestRebuild_LeavesAnotherRebuildsFileAloneWhenTheDatabaseIsHeld(t *testing.T) {
	dataDir := databaseWithLeftover(t)
	path := filepath.Join(dataDir, dbFilename)
	// Another rebuild holds the database and is part way through writing its fresh file.
	isHolding, stop := holdFromAnotherProcess(t, path)
	defer stop()
	if !isHolding {
		t.Fatal("the second process never held the database")
	}
	inProgress := []byte("another rebuild's work in progress")
	if err := os.WriteFile(path+".rebuilt", inProgress, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Rebuild(context.Background(), dataDir); err == nil {
		t.Fatal("Rebuild worked on a database another process holds, want an error")
	}
	if left, err := os.ReadFile(path + ".rebuilt"); err != nil || !bytes.Equal(left, inProgress) {
		t.Errorf("the other rebuild's file is %q, %v; want it left alone", left, err)
	}
}
