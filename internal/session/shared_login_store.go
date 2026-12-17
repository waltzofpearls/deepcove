package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/waltzofpearls/deepcove/internal/sharedlogin"
)

// SharedLoginStore keeps shared logins and login settings in the settings table. It lives here so the
// guest init can import sharedlogin without the database.
type SharedLoginStore struct{ db *sql.DB }

// NewSharedLoginStore keeps shared logins in db.
func NewSharedLoginStore(db *sql.DB) *SharedLoginStore { return &SharedLoginStore{db: db} }

// Load returns the shared login for agent, and false when there is none yet.
func (s *SharedLoginStore) Load(agent string) (sharedlogin.Login, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, sharedLoginKey(agent)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return sharedlogin.Login{}, false, nil
	}
	if err != nil {
		return sharedlogin.Login{}, false, fmt.Errorf("session: load the shared %s login: %w", agent, err)
	}
	var login sharedlogin.Login
	if err := json.Unmarshal([]byte(raw), &login); err != nil {
		return sharedlogin.Login{}, false, fmt.Errorf("session: read the shared %s login: %w", agent, err)
	}
	return login, true, nil
}

// Save replaces the shared login for agent.
func (s *SharedLoginStore) Save(agent string, login sharedlogin.Login) error {
	return saveSetting(s.db, sharedLoginKey(agent), login)
}

// LoadOtherAccounts returns what the host knows of other accounts, empty when none.
func (s *SharedLoginStore) LoadOtherAccounts(agent string) (sharedlogin.OtherAccounts, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, otherAccountsKey(agent)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return sharedlogin.OtherAccounts{}, nil
	}
	if err != nil {
		return sharedlogin.OtherAccounts{}, fmt.Errorf("session: load other %s accounts: %w", agent, err)
	}
	var others sharedlogin.OtherAccounts
	if err := json.Unmarshal([]byte(raw), &others); err != nil {
		return sharedlogin.OtherAccounts{}, fmt.Errorf("session: read other %s accounts: %w", agent, err)
	}
	return others, nil
}

// SaveOtherAccounts replaces what the host knows of other accounts.
func (s *SharedLoginStore) SaveOtherAccounts(agent string, others sharedlogin.OtherAccounts) error {
	return saveSetting(s.db, otherAccountsKey(agent), others)
}

// DefaultLoginMode is how new sessions log in when the user does not pick. Shared until changed.
func (s *SharedLoginStore) DefaultLoginMode(agent string) (LoginMode, error) {
	mode := LoginShared
	if _, err := loadSetting(s.db, defaultLoginModeKey(agent), &mode); err != nil {
		return "", fmt.Errorf("session: load the %s login default: %w", agent, err)
	}
	return mode, nil
}

// SetDefaultLoginMode records how new sessions log in.
func (s *SharedLoginStore) SetDefaultLoginMode(agent string, mode LoginMode) error {
	return saveSetting(s.db, defaultLoginModeKey(agent), mode)
}

func sharedLoginKey(agent string) string { return "shared-login/" + agent }

func otherAccountsKey(agent string) string { return "shared-login-others/" + agent }

func defaultLoginModeKey(agent string) string { return "login-mode-default/" + agent }
