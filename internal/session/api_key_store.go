package session

import (
	"database/sql"
	"fmt"
)

// APIKeyStore keeps the user's API keys in the settings table, one for each model provider. It knows a
// provider only by its id, and nothing about the agents that use the key.
type APIKeyStore struct{ db *sql.DB }

// NewAPIKeyStore keeps API keys in db.
func NewAPIKeyStore(db *sql.DB) *APIKeyStore { return &APIKeyStore{db: db} }

// apiKey returns the user's key for the provider, empty when none is saved.
func (s *APIKeyStore) apiKey(providerID string) (string, error) {
	var key string
	if _, err := loadSetting(s.db, apiKeyKey(providerID), &key); err != nil {
		return "", fmt.Errorf("session: load the %s API key: %w", providerID, err)
	}
	return key, nil
}

func (s *APIKeyStore) setAPIKey(providerID, key string) error {
	return saveSetting(s.db, apiKeyKey(providerID), key)
}

func (s *APIKeyStore) removeAPIKey(providerID string) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, apiKeyKey(providerID))
	return err
}

func apiKeyKey(providerID string) string { return "api-key/" + providerID }
