package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/waltzofpearls/deepcove/internal/sealed"
)

// loadSetting reads the settings row key into into, and reports whether there is one.
func loadSetting(db *sql.DB, key string, into any) (bool, error) {
	var raw string
	err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), into)
}

func saveSetting(db *sql.DB, key string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return saveSettingText(db, key, string(body))
}

func saveSettingText(db *sql.DB, key, text string) error {
	_, err := db.Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value
	`, key, text)
	return err
}

// secretRow is where a secret is kept sealed. It is not the row an earlier version kept it in, in the
// clear: that version finds no row, so going back to it means adding a key again and never a node that
// cannot read what it finds.
func secretRow(key string) string { return "secret/" + key }

// loadSecret reads a secret, which is kept sealed. One this machine's key cannot open reads as not set,
// so a lost key means logging in again and never a node that will not start.
func loadSecret(db *sql.DB, sealKey *sealed.Key, key string, into any) (bool, error) {
	var stored string
	err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, secretRow(key)).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw, err := sealKey.Open(secretRow(key), stored)
	if errors.Is(err, sealed.ErrCannotOpen) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), into)
}

func saveSecret(db *sql.DB, sealKey *sealed.Key, key string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	stored, err := sealKey.Seal(secretRow(key), string(body))
	if err != nil {
		return err
	}
	return saveSettingText(db, secretRow(key), stored)
}

func removeSecret(db *sql.DB, key string) error {
	_, err := db.Exec(`DELETE FROM settings WHERE key = ?`, secretRow(key))
	return err
}

// SealStoredSecrets moves every secret an earlier version kept in the clear into its sealed row, so an
// upgrade keeps each saved key and login. A row in the clear is the newer one, since only an earlier
// version writes it, so it takes the place of a sealed one. Run it after the migrations, which still
// move rows in the clear.
//
// It says how many it sealed, and how many sealed rows this machine's key cannot open, which read as
// not set.
func SealStoredSecrets(db *sql.DB, sealKey *sealed.Key) (sealedNow, cannotOpen int, err error) {
	rows, err := db.Query(`
		SELECT key, value FROM settings
		WHERE key LIKE 'api-key/%' OR key LIKE 'shared-login/%' OR key LIKE 'shared-login-others/%'
			OR key = ? OR key LIKE 'secret/%'
	`, llmProxyHeadersKey)
	if err != nil {
		return 0, 0, fmt.Errorf("session: read the stored secrets: %w", err)
	}
	inTheClear, alreadySealed := map[string]string{}, map[string]string{}
	for rows.Next() {
		var key, stored string
		if err := rows.Scan(&key, &stored); err != nil {
			_ = rows.Close()
			return 0, 0, fmt.Errorf("session: read the stored secrets: %w", err)
		}
		if strings.HasPrefix(key, secretRow("")) {
			alreadySealed[key] = stored
		} else {
			inTheClear[key] = stored
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, 0, fmt.Errorf("session: read the stored secrets: %w", err)
	}

	tx, err := db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	for key, value := range inTheClear {
		stored, err := sealKey.Seal(secretRow(key), value)
		if err != nil {
			return 0, 0, err
		}
		if _, err := tx.Exec(`
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value
		`, secretRow(key), stored); err != nil {
			return 0, 0, fmt.Errorf("session: seal %s: %w", key, err)
		}
		removed, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, key)
		if err != nil {
			return 0, 0, fmt.Errorf("session: seal %s: %w", key, err)
		}
		// A row the scan found and the delete did not is an index that lost it, which a rebuilt file mends.
		if count, err := removed.RowsAffected(); err != nil || count != 1 {
			return 0, 0, fmt.Errorf("session: seal %s: its row in the clear could not be removed (%d rows, %v). Stop deepcove and run: deepcove db rebuild", key, count, err)
		}
		delete(alreadySealed, secretRow(key))
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	for key, stored := range alreadySealed {
		if _, err := sealKey.Open(key, stored); err != nil {
			cannotOpen++
		}
	}
	return len(inTheClear), cannotOpen, nil
}
