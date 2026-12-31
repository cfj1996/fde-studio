package httpapi

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const tokenCipherPrefix = "enc:v1:"

// TokenCipher encrypts and decrypts Hub access/refresh tokens at rest using AES-256-GCM.
type TokenCipher struct {
	aead cipher.AEAD
}

// NewTokenCipher constructs an AES-256-GCM TokenCipher from a 32-byte raw key.
func NewTokenCipher(key []byte) (*TokenCipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("httpapi: session token KEK must be exactly 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("httpapi: init aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("httpapi: init gcm: %w", err)
	}
	return &TokenCipher{aead: aead}, nil
}

// NewTokenCipherFromBase64 decodes a base64-encoded 32-byte key into a TokenCipher.
func NewTokenCipherFromBase64(rawBase64 string) (*TokenCipher, error) {
	trimmed := strings.TrimSpace(rawBase64)
	if trimmed == "" {
		return nil, errors.New("httpapi: empty base64 KEK")
	}
	key, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("httpapi: decode base64 KEK: %w", err)
	}
	return NewTokenCipher(key)
}

// Encrypt seals plaintext into an authenticated "enc:v1:<base64>" ciphertext.
// Empty strings pass through as empty strings so optional tokens stay blank.
func (c *TokenCipher) Encrypt(plaintext string) (string, error) {
	if plaintext == "" || c == nil {
		return plaintext, nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("httpapi: generate nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return tokenCipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt opens an "enc:v1:<base64>" ciphertext. Non-prefixed values fail closed when a cipher is active.
func (c *TokenCipher) Decrypt(stored string) (string, error) {
	if stored == "" || c == nil {
		return stored, nil
	}
	if !strings.HasPrefix(stored, tokenCipherPrefix) {
		return "", errors.New("httpapi: stored token is not encrypted with enc:v1 envelope")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, tokenCipherPrefix))
	if err != nil {
		return "", fmt.Errorf("httpapi: decode ciphertext: %w", err)
	}
	ns := c.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("httpapi: ciphertext too short")
	}
	plain, err := c.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("httpapi: decrypt token: %w", err)
	}
	return string(plain), nil
}
