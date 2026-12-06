// Package secretbox encrypts sensitive values (Secret data, notification
// tokens) before they are written to the state database.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const prefix = "enc:v1:"

// Box encrypts and decrypts strings with AES-256-GCM.
type Box struct {
	aead cipher.AEAD
}

// LoadOrCreate reads the key file in dir, creating a new random key on first use.
func LoadOrCreate(dir string) (*Box, error) {
	path := filepath.Join(dir, "secret.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, key, 0o600); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return New(key)
}

// New creates a box from a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secret key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts s. Empty and already encrypted values are returned unchanged.
func (b *Box) Seal(s string) string {
	if b == nil || s == "" || strings.HasPrefix(s, prefix) {
		return s
	}
	nonce := make([]byte, b.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out := b.aead.Seal(nonce, nonce, []byte(s), nil)
	return prefix + base64.RawStdEncoding.EncodeToString(out)
}

// Open decrypts s. Values that are not encrypted are returned unchanged.
func (b *Box) Open(s string) (string, error) {
	if b == nil || !strings.HasPrefix(s, prefix) {
		return s, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(s, prefix))
	if err != nil {
		return "", err
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return "", errors.New("ciphertext too short")
	}
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", errors.New("cannot decrypt value (was the secret key replaced?)")
	}
	return string(plain), nil
}

// IsSealed reports whether s is an encrypted value.
func IsSealed(s string) bool { return strings.HasPrefix(s, prefix) }
