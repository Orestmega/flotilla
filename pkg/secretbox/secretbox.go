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

// Seal encrypts s, whatever it looks like. Only an empty value is returned
// unchanged.
func (b *Box) Seal(s string) string {
	if b == nil || s == "" {
		return s
	}
	nonce := make([]byte, b.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out := b.aead.Seal(nonce, nonce, []byte(s), nil)
	return prefix + base64.RawStdEncoding.EncodeToString(out)
}

// Open decrypts a value from Seal. Other text is returned unchanged:
// version 0.1.0 stored a value that began like an encrypted one as it was.
func (b *Box) Open(s string) (string, error) {
	if b == nil {
		return s, nil
	}
	raw, ok := b.sealed(s)
	if !ok {
		return s, nil
	}
	n := b.aead.NonceSize()
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", errors.New("cannot decrypt value (was the secret key replaced?)")
	}
	return string(plain), nil
}

// sealed returns the encrypted bytes of s, if it can come from Seal.
func (b *Box) sealed(s string) (raw []byte, ok bool) {
	text, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return nil, false
	}
	raw, err := base64.RawStdEncoding.DecodeString(text)
	return raw, err == nil && len(raw) > b.aead.NonceSize()+b.aead.Overhead()
}
