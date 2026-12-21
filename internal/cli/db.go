package cli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"runtime"

	"golang.org/x/term"

	"github.com/waltzofpearls/deepcove/internal/config"
	"github.com/waltzofpearls/deepcove/internal/db"
	"github.com/waltzofpearls/deepcove/internal/sealed"
	"github.com/waltzofpearls/deepcove/internal/session"
)

// cmdDB handles `deepcove db`: putting a database right again when an index has stopped seeing rows
// that are still there, and rebuilding its file so it holds no old bytes of a key or a login.
func cmdDB(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: deepcove db <check|repair|rebuild>")
	}
	if args[0] == "help" || hasHelpArg(args) {
		fmt.Println("usage: deepcove db <check|repair|rebuild>, with deepcove stopped")
		return nil
	}
	switch args[0] {
	case "check":
		return runOnDatabase(ctx, checkDatabase)
	case "repair":
		return runOnDatabase(ctx, repairDatabase)
	case "rebuild":
		return rebuildDatabase(ctx)
	default:
		return fmt.Errorf("unknown command %q: deepcove db <check|repair|rebuild>", args[0])
	}
}

// runOnDatabase opens the database, which only works with deepcove stopped, and runs one command on it.
func runOnDatabase(ctx context.Context, run func(context.Context, *sql.DB) error) error {
	cfg, err := config.Load(ctx)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	database, err := db.Open(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("db: %w (stop deepcove first, it holds the database)", err)
	}
	defer func() { _ = database.Close() }()

	ready, err := db.SetUp(ctx, database)
	if err != nil {
		return err
	}
	if !ready {
		return fmt.Errorf("%w: start deepcove once and it builds one", db.ErrNotSetUp)
	}
	return run(ctx, database)
}

// rebuildDatabase rebuilds the database file, which is what removes the old bytes of a key or a login an
// earlier version kept in the clear.
func rebuildDatabase(ctx context.Context) error {
	cfg, err := config.Load(ctx)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := sealBeforeRebuild(ctx, cfg.DataDir); err != nil {
		// Sealing stops on an index that lost a row. A rebuilt file has fresh indexes, so it is rebuilt
		// first and sealed after, and then rebuilt once more to drop the bytes the sealing left.
		if rebuildErr := db.Rebuild(ctx, cfg.DataDir); rebuildErr != nil {
			return errors.Join(err, rebuildErr)
		}
		if err := sealBeforeRebuild(ctx, cfg.DataDir); err != nil {
			return err
		}
	}
	if err := db.Rebuild(ctx, cfg.DataDir); err != nil {
		return err
	}
	fmt.Println(successMark(runtime.GOOS != "windows" && term.IsTerminal(int(os.Stdout.Fd()))), "database was rebuilt successfully")
	fmt.Println("checked against the original, and the original has been deleted")
	return nil
}

// successMark is the check mark in front of a line that says a command worked, green where the output
// shows color. Windows consoles may not understand the color codes.
func successMark(showsColor bool) string {
	if showsColor {
		return "\033[32m✓\033[0m"
	}
	return "✓"
}

// sealBeforeRebuild brings the database to where a start would: migrated, then every secret sealed. A
// rebuild of rows still in the clear would only copy them, and a row sealed before a migration moved it
// could never be opened again.
func sealBeforeRebuild(ctx context.Context, dataDir string) error {
	database, err := db.Open(dataDir)
	if err != nil {
		return fmt.Errorf("db: %w (stop deepcove first, it holds the database)", err)
	}
	defer func() { _ = database.Close() }()
	ready, err := db.SetUp(ctx, database)
	if err != nil {
		return err
	}
	if !ready {
		return fmt.Errorf("%w: start deepcove once and it builds one", db.ErrNotSetUp)
	}
	if err := db.Migrate(database); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	sealKey, err := sealed.LoadOrCreateKey(dataDir)
	if err != nil {
		return err
	}
	_, _, err = session.SealStoredSecrets(database, sealKey)
	return err
}

func checkDatabase(ctx context.Context, database *sql.DB) error {
	if err := db.VerifyIndexes(ctx, database); err != nil {
		return err
	}
	fmt.Println("the database looks healthy")
	return nil
}

func repairDatabase(ctx context.Context, database *sql.DB) error {
	rebuilt, err := db.RebuildIndexes(ctx, database)
	if err != nil {
		return err
	}
	for _, name := range rebuilt {
		fmt.Println("rebuilt", name)
	}
	if len(rebuilt) == 0 {
		fmt.Println("no rebuildable index, so there was nothing to put right")
	}

	switch err := db.VerifyIndexes(ctx, database); {
	case err == nil:
		fmt.Println("the database looks healthy")
		return nil
	case errors.Is(err, db.ErrIndexLostRows):
		// What is left is the index behind the UNIQUE constraint, which cannot be dropped.
		return fmt.Errorf("%w\nthe damage is in a constraint, which this cannot rebuild", err)
	default:
		return err
	}
}
