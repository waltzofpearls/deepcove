package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Rebuild copies the database in dataDir into a fresh file and puts that in its place. DuckDB leaves the
// old bytes of a changed or deleted row in the file, so this is what removes a key or a login that was
// once stored in the clear. It needs deepcove stopped.
//
// The original is never changed, and stays locked against every other process until the fresh file is
// in its place. The fresh file is checked against it table by table and opened by itself, the original
// is kept as a backup during the swap, and the backup is deleted only once the file in place is the one
// that was checked. A failure at any step leaves the original.
func Rebuild(ctx context.Context, dataDir string) error {
	path := filepath.Join(dataDir, dbFilename)
	fresh, backup := path+".rebuilt", path+".backup"
	if _, err := os.Stat(backup); err == nil {
		return fmt.Errorf("db: an earlier rebuild left its backup at %s. If deepcove works, delete it and run this again", backup)
	}
	unlock, err := copyAndCheck(ctx, path, fresh)
	if err != nil {
		return err
	}
	defer unlock()
	// Windows cannot replace a file that is open, so there the lock is given up just before the swap. All
	// the slow work is done by now, which leaves no time for another process to open, write and close.
	if runtime.GOOS == "windows" {
		unlock()
	}
	return swapIn(dataDir, path, fresh, backup)
}

// swapIn puts the fresh file, already checked, in the original's place, and deletes the original.
func swapIn(dataDir, path, fresh, backup string) error {
	// A write ahead log beside the original would be played back into the fresh file.
	if _, err := os.Stat(path + ".wal"); err == nil {
		_ = removeWithWAL(fresh)
		return fmt.Errorf("db: %s has changes that are not written into it yet, so nothing was changed", path)
	}
	checked, err := os.Stat(fresh)
	if err != nil {
		_ = removeWithWAL(fresh)
		return fmt.Errorf("db: %w", err)
	}

	// A hard link costs nothing and cannot be half done.
	if err := os.Link(path, backup); err != nil {
		_ = removeWithWAL(fresh)
		return fmt.Errorf("db: back up the original: %w", err)
	}
	if err := os.Rename(fresh, path); err != nil {
		_ = os.Remove(backup)
		_ = removeWithWAL(fresh)
		return fmt.Errorf("db: put the fresh file in place: %w", err)
	}
	inPlace, err := os.Stat(path)
	if err != nil || !os.SameFile(checked, inPlace) {
		return fmt.Errorf("db: the file now at %s is not the one that was checked (%v). The original is at %s", path, err, backup)
	}
	// The fresh file was put on disk before the swap. The swap and the delete are each put on disk too, so
	// a power cut never undoes a rebuild that reported success, which would bring the old bytes back.
	if err := syncFolder(dataDir); err != nil {
		return fmt.Errorf("db: the rebuilt database is in place but may not survive a power cut, so its backup was kept at %s: %w", backup, err)
	}
	if err := os.Remove(backup); err != nil {
		return fmt.Errorf("db: the rebuild worked, but its backup still holds the old bytes. Delete %s: %w", backup, err)
	}
	if err := syncFolder(dataDir); err != nil {
		return fmt.Errorf("db: the rebuild worked, but a power cut could bring its backup back. Check that %s is gone: %w", backup, err)
	}
	return nil
}

// syncFile puts a file's bytes on disk. Windows only flushes a file that is open for writing.
func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	return file.Sync()
}

// syncFolder puts a folder's list of files on disk, which is what makes a rename or a delete survive a
// power cut. Windows cannot sync a folder, and keeps the list safe itself.
func syncFolder(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	folder, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }()
	return folder.Sync()
}

// copyAndCheck writes everything in the database at path into a new file at fresh. It fails unless
// every table came out with the same rows and the fresh file opens by itself and passes the check
// `deepcove db check` runs.
//
// The original is left open, which keeps it locked against any other process: a deepcove that starts
// cannot open it, write to it and lose what it wrote. unlock lets go of it, and may be called twice.
func copyAndCheck(ctx context.Context, path, fresh string) (unlock func(), err error) {
	database, err := sql.Open("duckdb", path)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	// One connection, so the attached file is the same one in every statement.
	conn, err := database.Conn(ctx)
	if err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("db: open %s: %w (stop deepcove first, it holds the database)", path, err)
	}
	unlock = func() {
		_ = conn.Close()
		_ = database.Close()
	}
	// Only now that the original is locked: an earlier attempt's file is nobody else's work in progress.
	if err := removeWithWAL(fresh); err != nil {
		unlock()
		return nil, fmt.Errorf("db: clear an earlier attempt: %w", err)
	}
	if err := copyInto(ctx, conn, fresh); err != nil {
		_ = removeWithWAL(fresh)
		unlock()
		return nil, err
	}
	return unlock, nil
}

func copyInto(ctx context.Context, conn *sql.Conn, fresh string) error {
	var original string
	if err := conn.QueryRowContext(ctx, `SELECT current_database()`).Scan(&original); err != nil {
		return fmt.Errorf("db: name the database: %w", err)
	}
	statements := []string{
		`CHECKPOINT`,
		`ATTACH '` + strings.ReplaceAll(fresh, `'`, `''`) + `' AS rebuilt`,
		`COPY FROM DATABASE ` + quoteIdentifier(original) + ` TO rebuilt`,
	}
	for _, statement := range statements {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("db: copy into a fresh file: %w", err)
		}
	}
	if err := sameContent(ctx, conn, original, "rebuilt"); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `DETACH rebuilt`); err != nil {
		return fmt.Errorf("db: close the fresh file: %w", err)
	}
	if err := os.Chmod(fresh, 0o600); err != nil {
		return fmt.Errorf("db: close the fresh file to other users: %w", err)
	}
	// A write ahead log beside the fresh file means it did not close cleanly, and the swap would lose it.
	if _, err := os.Stat(fresh + ".wal"); err == nil {
		return fmt.Errorf("db: the fresh file did not close cleanly, so nothing was changed")
	}
	if err := verifyDatabaseFile(ctx, fresh); err != nil {
		return fmt.Errorf("db: the fresh file failed its check, so nothing was changed: %w", err)
	}
	if err := syncFile(fresh); err != nil {
		return fmt.Errorf("db: put the fresh file on disk: %w", err)
	}
	return nil
}

// sameContent compares two attached databases: the same tables and indexes, and in every table the
// same number of rows with the same checksum over all of them.
func sameContent(ctx context.Context, conn *sql.Conn, original, copied string) error {
	for _, catalog := range []string{"duckdb_tables()", "duckdb_indexes()"} {
		var inOriginal, inCopy int
		count := `SELECT count(*) FROM ` + catalog + ` WHERE database_name = ?`
		if err := conn.QueryRowContext(ctx, count, original).Scan(&inOriginal); err != nil {
			return fmt.Errorf("db: compare the copy: %w", err)
		}
		if err := conn.QueryRowContext(ctx, count, copied).Scan(&inCopy); err != nil {
			return fmt.Errorf("db: compare the copy: %w", err)
		}
		if inOriginal != inCopy {
			return fmt.Errorf("db: the copy has %d of %d entries in %s", inCopy, inOriginal, catalog)
		}
	}
	rows, err := conn.QueryContext(ctx,
		`SELECT schema_name, table_name FROM duckdb_tables() WHERE database_name = ?`, original)
	if err != nil {
		return fmt.Errorf("db: list the tables: %w", err)
	}
	var tables []string
	for rows.Next() {
		var schema, table string
		if err := rows.Scan(&schema, &table); err != nil {
			_ = rows.Close()
			return fmt.Errorf("db: list the tables: %w", err)
		}
		tables = append(tables, quoteIdentifier(schema)+"."+quoteIdentifier(table))
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("db: list the tables: %w", err)
	}
	for _, table := range tables {
		inOriginal, err := tableFingerprint(ctx, conn, quoteIdentifier(original)+"."+table)
		if err != nil {
			return err
		}
		inCopy, err := tableFingerprint(ctx, conn, quoteIdentifier(copied)+"."+table)
		if err != nil {
			return err
		}
		if inOriginal != inCopy {
			return fmt.Errorf("db: table %s differs in the copy: %s rows and checksum, want %s", table, inCopy, inOriginal)
		}
	}
	return nil
}

// tableFingerprint is a table's row count and a checksum over every row, whatever their order. The
// checksum is a sum, so two equal rows do not cancel out.
func tableFingerprint(ctx context.Context, conn *sql.Conn, table string) (string, error) {
	var rowCount int
	var checksum string
	query := `SELECT count(*), coalesce(sum(hash(whole_row)::HUGEINT), 0)::VARCHAR FROM ` + table + ` AS whole_row`
	if err := conn.QueryRowContext(ctx, query).Scan(&rowCount, &checksum); err != nil {
		return "", fmt.Errorf("db: checksum %s: %w", table, err)
	}
	return fmt.Sprintf("%d/%s", rowCount, checksum), nil
}

// verifyDatabaseFile opens a database file by itself and runs the check `deepcove db check` runs.
func verifyDatabaseFile(ctx context.Context, path string) error {
	database, err := sql.Open("duckdb", path)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()
	return VerifyIndexes(ctx, database)
}

func removeWithWAL(path string) error {
	for _, file := range []string{path, path + ".wal"} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func quoteIdentifier(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
