package db

import (
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"testing/fstest"

	_ "github.com/marcboeker/go-duckdb/v2"

	"github.com/waltzofpearls/deepcove"
)

// fakeMigrations builds an in-memory migration filesystem rooted at
// "db/migrations/" so the tests look like the real embed layout.
func fakeMigrations(files map[string]string) fstest.MapFS {
	out := fstest.MapFS{}
	for name, body := range files {
		out[filepath.Join("db", "migrations", name)] = &fstest.MapFile{Data: []byte(body)}
	}
	return out
}

func TestMigrate_MovesAPIKeysFromAgentsToProviders(t *testing.T) {
	const moveKeys = "0003_api_keys_by_provider.sql"
	cases := []struct {
		name string
		// before are the API key rows a node holds when it upgrades.
		before map[string]string
		want   map[string]string
	}{
		{
			name:   "keys saved for the agents move to their providers",
			before: map[string]string{"api-key/claude": `"sk-ant-1"`, "api-key/codex": `"sk-proj-2"`},
			want:   map[string]string{"api-key/anthropic": `"sk-ant-1"`, "api-key/openai": `"sk-proj-2"`},
		},
		{
			name:   "one key only",
			before: map[string]string{"api-key/codex": `"sk-proj-2"`},
			want:   map[string]string{"api-key/openai": `"sk-proj-2"`},
		},
		{
			name:   "a key already kept for the provider wins",
			before: map[string]string{"api-key/claude": `"sk-old"`, "api-key/anthropic": `"sk-new"`},
			want:   map[string]string{"api-key/anthropic": `"sk-new"`},
		},
		{name: "no keys", want: map[string]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, err := sql.Open("duckdb", "")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = database.Close() }()
			// The node as an earlier version left it: every migration but this one.
			earlier := fstest.MapFS{}
			names, err := listMigrations(deepcove.Migrations(), migrationsDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				if name >= moveKeys {
					continue
				}
				body, err := fs.ReadFile(deepcove.Migrations(), migrationsDir+"/"+name)
				if err != nil {
					t.Fatal(err)
				}
				earlier[migrationsDir+"/"+name] = &fstest.MapFile{Data: body}
			}
			if err := migrate(database, earlier, migrationsDir); err != nil {
				t.Fatalf("the earlier migrations: %v", err)
			}
			for key, value := range tc.before {
				if _, err := database.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)`, key, value); err != nil {
					t.Fatal(err)
				}
			}

			if err := Migrate(database); err != nil {
				t.Fatalf("Migrate: %v", err)
			}
			rows, err := database.Query(`SELECT key, value FROM settings WHERE key LIKE 'api-key/%'`)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			got := map[string]string{}
			for rows.Next() {
				var key, value string
				if err := rows.Scan(&key, &value); err != nil {
					t.Fatal(err)
				}
				got[key] = value
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("API key rows = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestMigrate exercises every path through the migrator: fresh
// install, idempotent re-runs, the load-bearing out-of-order
// detection (the bug we caught in review), and rollback when one
// file's SQL fails. priorFiles seeds the DB with an earlier
// migration run before the call under test, mimicking a returning
// operator who picked up new files.
func TestMigrate(t *testing.T) {
	tests := []struct {
		name        string
		priorFiles  map[string]string // applied first to set up initial state; nil = skip
		files       map[string]string // applied in the call under test
		wantErrIs   error             // if non-nil, errors.Is(err, wantErrIs) must hold
		wantAnyErr  bool              // if true, expect a non-nil error of any shape
		wantApplied []string          // expected versions in schema_migrations after all runs
	}{
		{
			name: "fresh DB applies all in order",
			files: map[string]string{
				"0001_a.sql": `CREATE TABLE a (id INTEGER);`,
				"0002_b.sql": `CREATE TABLE b (id INTEGER);`,
			},
			wantApplied: []string{"0001_a.sql", "0002_b.sql"},
		},
		{
			name: "idempotent re-run is a no-op",
			priorFiles: map[string]string{
				"0001_a.sql": `CREATE TABLE a (id INTEGER);`,
			},
			files: map[string]string{
				"0001_a.sql": `CREATE TABLE a (id INTEGER);`,
			},
			wantApplied: []string{"0001_a.sql"},
		},
		{
			name: "refuses out-of-order migration with newer file behind already-applied",
			priorFiles: map[string]string{
				"0001_a.sql": `CREATE TABLE a (id INTEGER);`,
				"0003_c.sql": `CREATE TABLE c (id INTEGER);`,
			},
			files: map[string]string{
				"0001_a.sql": `CREATE TABLE a (id INTEGER);`,
				"0002_b.sql": `CREATE TABLE b (id INTEGER);`,
				"0003_c.sql": `CREATE TABLE c (id INTEGER);`,
			},
			wantErrIs:   ErrOutOfOrderMigration,
			wantApplied: []string{"0001_a.sql", "0003_c.sql"},
		},
		{
			name: "failed migration rolls back; earlier migrations stay applied",
			files: map[string]string{
				"0001_a.sql":   `CREATE TABLE a (id INTEGER);`,
				"0002_bad.sql": `THIS IS NOT VALID SQL;`,
			},
			wantAnyErr:  true,
			wantApplied: []string{"0001_a.sql"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openMemDB(t)
			defer func() { _ = db.Close() }()

			if tc.priorFiles != nil {
				if err := migrate(db, fakeMigrations(tc.priorFiles), "db/migrations"); err != nil {
					t.Fatalf("priorFiles migrate failed: %v", err)
				}
			}

			gotErr := migrate(db, fakeMigrations(tc.files), "db/migrations")
			assertErr(t, gotErr, tc.wantErrIs, tc.wantAnyErr)

			if !slices.Equal(sortedAppliedVersions(t, db), tc.wantApplied) {
				t.Errorf("applied versions: want %v, got %v", tc.wantApplied, sortedAppliedVersions(t, db))
			}
		})
	}
}

// assertErr is the table-test verdict for the (wantErrIs, wantAnyErr,
// got) tuple.
func assertErr(t *testing.T, got, wantIs error, wantAny bool) {
	t.Helper()
	switch {
	case wantIs != nil:
		if !errors.Is(got, wantIs) {
			t.Errorf("want errors.Is(err, %v), got %v", wantIs, got)
		}
	case wantAny:
		if got == nil {
			t.Errorf("want any error, got nil")
		}
	default:
		if got != nil {
			t.Errorf("want nil error, got %v", got)
		}
	}
}

// sortedAppliedVersions returns the schema_migrations contents as a
// sorted slice, suitable for slices.Equal comparison in tests.
func sortedAppliedVersions(t *testing.T, db *sql.DB) []string {
	t.Helper()
	applied := mustLoadApplied(t, db)
	out := make([]string, 0, len(applied))
	for v := range applied {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// onDisk is a file-backed database. The transaction crash this directive exists for only happens on a
// real file, so an in-memory database would let the bug straight back in.
func onDisk(t *testing.T) *sql.DB {
	t.Helper()
	database, err := sql.Open("duckdb", filepath.Join(t.TempDir(), "test.duckdb"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func TestMigrateWithoutATransaction(t *testing.T) {
	database := onDisk(t)

	files := fakeMigrations(map[string]string{
		"0001_init.sql": `CREATE TABLE t (id TEXT PRIMARY KEY, owner TEXT, old_name TEXT);
			CREATE INDEX t_owner_idx ON t(owner);
			INSERT INTO t VALUES ('one', 'local', 'kept');`,
		// Dropping an index and renaming a column in one transaction aborts the DuckDB process, so this
		// is the shape the directive exists for.
		"0002_rename.sql": `-- deepcove:no-transaction
			DROP INDEX IF EXISTS t_owner_idx;
			ALTER TABLE t RENAME COLUMN old_name TO new_name;
			CREATE INDEX IF NOT EXISTS t_owner_idx ON t(owner);`,
	})
	if err := migrate(database, files, migrationsDir); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var value string
	if err := database.QueryRow(`SELECT new_name FROM t WHERE id = 'one'`).Scan(&value); err != nil {
		t.Fatalf("read the renamed column: %v", err)
	}
	if value != "kept" {
		t.Errorf("value %q, want it carried across the rename", value)
	}
	applied := mustLoadApplied(t, database)
	if !applied["0002_rename.sql"] {
		t.Error("the migration was not recorded")
	}
}

// Without the directive a failure has to leave nothing behind, which is the whole reason the default
// stays transactional.
func TestMigrateRollsBackWithoutTheDirective(t *testing.T) {
	database := onDisk(t)

	files := fakeMigrations(map[string]string{
		"0001_broken.sql": `CREATE TABLE a (id TEXT);
			CREATE TABLE b (id TEXT);
			THIS IS NOT SQL;`,
	})
	if err := migrate(database, files, migrationsDir); err == nil {
		t.Fatal("migrate: want an error")
	}

	var tables int
	if err := database.QueryRow(
		`SELECT count(*) FROM duckdb_tables() WHERE table_name IN ('a', 'b')`).Scan(&tables); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 0 {
		t.Errorf("%d tables survived a failed migration, want none", tables)
	}
	if applied := mustLoadApplied(t, database); applied["0001_broken.sql"] {
		t.Error("a failed migration was recorded as applied")
	}
}
