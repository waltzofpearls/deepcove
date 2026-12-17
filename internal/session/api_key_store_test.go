package session

import (
	"testing"

	"github.com/waltzofpearls/deepcove/internal/db"
)

func TestAPIKeyStore_RoundTrip(t *testing.T) {
	store := NewAPIKeyStore(db.OpenForTest(t), testSealKey(t))

	if key, err := store.apiKey("anthropic"); err != nil || key != "" {
		t.Fatalf("apiKey before any save = %q, %v; want none", key, err)
	}
	if err := store.setAPIKey("anthropic", "sk-ant-1234"); err != nil {
		t.Fatalf("setAPIKey: %v", err)
	}
	if err := store.setAPIKey("openai", "sk-proj-5678"); err != nil {
		t.Fatalf("setAPIKey: %v", err)
	}
	if key, err := store.apiKey("anthropic"); err != nil || key != "sk-ant-1234" {
		t.Errorf("apiKey = %q, %v; want the saved key", key, err)
	}
	if err := store.removeAPIKey("anthropic"); err != nil {
		t.Fatalf("removeAPIKey: %v", err)
	}
	if key, err := store.apiKey("anthropic"); err != nil || key != "" {
		t.Errorf("apiKey after removing = %q, %v; want none", key, err)
	}
	if key, err := store.apiKey("openai"); err != nil || key != "sk-proj-5678" {
		t.Errorf("the other provider's key = %q, %v; want it untouched", key, err)
	}
}
