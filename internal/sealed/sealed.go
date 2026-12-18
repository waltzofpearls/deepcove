// Package sealed encrypts the secrets a node keeps in its database: API keys, logins and the headers of
// its LLM proxy. The key that opens them lives in its own file, so a copy of the database alone gives
// none of them away. It does not stop a program that runs as the same user, which can read both files.
package sealed

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	keyFileName = "secret-key"
	keySize     = 32
	// prefix marks a sealed value and names how it was sealed.
	prefix = "sealed:v1:"
)

// ErrCannotOpen is what opening a value gives when this key did not seal it, or the value was changed.
var ErrCannotOpen = errors.New("sealed: this machine's key cannot open the value")

// Key seals values and opens them again.
type Key struct{ aead cipher.AEAD }

// LoadOrCreateKey reads the node's key from dataDir, and makes one when there is none yet. A file that
// is there but is not a key is an error and is left alone, since replacing it would lose for good
// whatever the real key sealed.
func LoadOrCreateKey(dataDir string) (*Key, error) {
	path := filepath.Join(dataDir, keyFileName)
	secret, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		secret = make([]byte, keySize)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("sealed: make a key: %w", err)
		}
		if err := writeKeyFile(path, secret); err != nil {
			return nil, fmt.Errorf("sealed: save the key: %w", err)
		}
	case err != nil:
		return nil, fmt.Errorf("sealed: read the key: %w", err)
	case len(secret) != keySize:
		return nil, fmt.Errorf("sealed: %s is not a key: it holds %d bytes, not %d. Put the real one back, or move this file away to start with a new key and add your keys and logins again", path, len(secret), keySize)
	}
	return NewKey(secret)
}

// writeKeyFile puts the key on disk for good before anything is sealed with it: a key lost to a power
// cut would take every secret sealed since with it. Only the owner can read the file.
func writeKeyFile(path string, secret []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".secret-key-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	if _, err := temp.Write(secret); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return err
	}
	return syncFolder(filepath.Dir(path))
}

// syncFolder puts a folder's list of files on disk, which is what makes a rename survive a power cut.
// Windows cannot sync a folder, and keeps the list safe itself.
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

// NewKey makes a key from 32 secret bytes.
func NewKey(secret []byte) (*Key, error) {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, fmt.Errorf("sealed: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("sealed: %w", err)
	}
	return &Key{aead: aead}, nil
}

// Seal encrypts value for the place called name. A sealed value only opens under the same name, so it
// cannot be moved to another place.
func (k *Key) Seal(name, value string) (string, error) {
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("sealed: %w", err)
	}
	return prefix + base64.RawStdEncoding.EncodeToString(k.aead.Seal(nonce, nonce, []byte(value), []byte(name))), nil
}

// Open returns the value Seal was given for name.
func (k *Key) Open(name, stored string) (string, error) {
	encoded, isSealed := strings.CutPrefix(stored, prefix)
	raw, err := base64.RawStdEncoding.DecodeString(encoded)
	if !isSealed || err != nil || len(raw) < k.aead.NonceSize() {
		return "", ErrCannotOpen
	}
	nonce, sealedValue := raw[:k.aead.NonceSize()], raw[k.aead.NonceSize():]
	value, err := k.aead.Open(nil, nonce, sealedValue, []byte(name))
	if err != nil {
		return "", ErrCannotOpen
	}
	return string(value), nil
}
