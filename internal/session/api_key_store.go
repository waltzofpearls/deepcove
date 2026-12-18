package session

import (
	"database/sql"
	"fmt"

	"github.com/waltzofpearls/deepcove/internal/sealed"
)

// APIKeyStore keeps the user's API keys in the settings table, one for each model provider. It knows a
// provider only by its id, and nothing about the agents that use the key.
type APIKeyStore struct {
	db      *sql.DB
	sealKey *sealed.Key
}

// NewAPIKeyStore keeps API keys in db, sealed with sealKey.
func NewAPIKeyStore(db *sql.DB, sealKey *sealed.Key) *APIKeyStore {
	return &APIKeyStore{db: db, sealKey: sealKey}
}

// apiKey returns the user's key for the provider, empty when none is saved.
func (s *APIKeyStore) apiKey(providerID string) (string, error) {
	var key string
	if _, err := loadSecret(s.db, s.sealKey, apiKeyKey(providerID), &key); err != nil {
		return "", fmt.Errorf("session: load the %s API key: %w", providerID, err)
	}
	return key, nil
}

func (s *APIKeyStore) setAPIKey(providerID, key string) error {
	return saveSecret(s.db, s.sealKey, apiKeyKey(providerID), key)
}

func (s *APIKeyStore) removeAPIKey(providerID string) error {
	return removeSecret(s.db, apiKeyKey(providerID))
}

func apiKeyKey(providerID string) string { return "api-key/" + providerID }
