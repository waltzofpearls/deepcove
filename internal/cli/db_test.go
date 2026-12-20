package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/waltzofpearls/deepcove/internal/db"
	"github.com/waltzofpearls/deepcove/internal/sealed"
)

func TestSealBeforeRebuild_MigratesFirst(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	database, err := db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	// A node that never started on this version: its key is still under the agent's name, and the
	// migration that moves it to the provider has not run.
	statements := []string{
		`DELETE FROM schema_migrations WHERE version = '0003_api_keys_by_provider.sql'`,
		`INSERT INTO settings (key, value) VALUES ('api-key/claude', '"sk-ant-1234"')`,
	}
	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	if err := sealBeforeRebuild(ctx, dataDir); err != nil {
		t.Fatalf("sealBeforeRebuild: %v", err)
	}
	database, err = db.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	rows, err := database.Query(`SELECT key, value FROM settings`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	stored := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			t.Fatal(err)
		}
		stored[key] = value
	}
	const row = "secret/api-key/anthropic"
	if len(stored) != 1 || !strings.HasPrefix(stored[row], "sealed:") {
		t.Fatalf("settings = %v, want only the Anthropic key, sealed", stored)
	}
	sealKey, err := sealed.LoadOrCreateKey(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := sealKey.Open(row, stored[row]); value != `"sk-ant-1234"` || err != nil {
		t.Errorf("the sealed key opens as %q, %v; want the key saved before", value, err)
	}
}

func TestSuccessMark(t *testing.T) {
	cases := []struct {
		name       string
		showsColor bool
		want       string
	}{
		{name: "green where the output shows color", showsColor: true, want: "\033[32m✓\033[0m"},
		{name: "plain where it does not, such as a file or a pipe", want: "✓"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := successMark(tc.showsColor); got != tc.want {
				t.Errorf("successMark = %q, want %q", got, tc.want)
			}
		})
	}
}
