package session

import (
	"database/sql"
	"fmt"

	"github.com/waltzofpearls/deepcove/internal/sealed"
	"github.com/waltzofpearls/deepcove/internal/sharedlogin"
)

// SharedLoginStore keeps shared logins and login settings in the settings table. It lives here so the
// guest init can import sharedlogin without the database.
type SharedLoginStore struct {
	db      *sql.DB
	sealKey *sealed.Key
}

// NewSharedLoginStore keeps shared logins in db, sealed with sealKey.
func NewSharedLoginStore(db *sql.DB, sealKey *sealed.Key) *SharedLoginStore {
	return &SharedLoginStore{db: db, sealKey: sealKey}
}

// Load returns the shared login for agent, and false when there is none yet.
func (s *SharedLoginStore) Load(agent string) (sharedlogin.Login, bool, error) {
	var login sharedlogin.Login
	found, err := loadSecret(s.db, s.sealKey, sharedLoginKey(agent), &login)
	if err != nil {
		return sharedlogin.Login{}, false, fmt.Errorf("session: load the shared %s login: %w", agent, err)
	}
	return login, found, nil
}

// Save replaces the shared login for agent.
func (s *SharedLoginStore) Save(agent string, login sharedlogin.Login) error {
	return saveSecret(s.db, s.sealKey, sharedLoginKey(agent), login)
}

// LoadOtherAccounts returns what the host knows of other accounts, empty when none.
func (s *SharedLoginStore) LoadOtherAccounts(agent string) (sharedlogin.OtherAccounts, error) {
	var others sharedlogin.OtherAccounts
	if _, err := loadSecret(s.db, s.sealKey, otherAccountsKey(agent), &others); err != nil {
		return sharedlogin.OtherAccounts{}, fmt.Errorf("session: load other %s accounts: %w", agent, err)
	}
	return others, nil
}

// SaveOtherAccounts replaces what the host knows of other accounts.
func (s *SharedLoginStore) SaveOtherAccounts(agent string, others sharedlogin.OtherAccounts) error {
	return saveSecret(s.db, s.sealKey, otherAccountsKey(agent), others)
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
