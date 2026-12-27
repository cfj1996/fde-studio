package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

const (
	// EnvelopeAlgAES256GCM identifies AES-256-GCM envelope encryption.
	EnvelopeAlgAES256GCM = "AES-256-GCM-ENVELOPE"
	aes256KeySize        = 32
)

var (
	// ErrInvalidKeyLength is returned when a KEK is not exactly 32 bytes (AES-256).
	ErrInvalidKeyLength = errors.New("security: key must be exactly 32 bytes for AES-256")
	// ErrUnknownKeyVersion is returned when the requested KEK version is not present in the keyring.
	ErrUnknownKeyVersion = errors.New("security: unknown key_version")
	// ErrCannotRetireActiveKey is returned when attempting to retire the currently active KEK version.
	ErrCannotRetireActiveKey = errors.New("security: cannot retire active key_version")
	// ErrInvalidEnvelope is returned when an EncryptedEnvelope is nil, malformed, or uses an unsupported alg.
	ErrInvalidEnvelope = errors.New("security: invalid encrypted envelope")
)

// EncryptedEnvelope stores a DEK-encrypted payload and its KEK-wrapped DEK with key_version metadata.
// Secrets are never stored in plaintext at rest.
type EncryptedEnvelope struct {
	KeyVersion string `json:"key_version"`
	Alg        string `json:"alg"`
	WrappedDEK string `json:"wrapped_dek"`
	Ciphertext string `json:"ciphertext"`
}

// EnvelopeCipher implements thread-safe AES-256-GCM envelope encryption with KEK key_version rotation.
type EnvelopeCipher struct {
	mu            sync.RWMutex
	activeVersion string
	keks          map[string][]byte
}

// NewEnvelopeCipher initializes an EnvelopeCipher with an active KEK version and key map.
// Every KEK must be exactly 32 bytes. Input key slices are copied defensively.
func NewEnvelopeCipher(activeVersion string, keks map[string][]byte) (*EnvelopeCipher, error) {
	if activeVersion == "" {
		return nil, ErrUnknownKeyVersion
	}
	copied := make(map[string][]byte, len(keks))
	for ver, key := range keks {
		if ver == "" {
			return nil, ErrUnknownKeyVersion
		}
		if len(key) != aes256KeySize {
			return nil, fmt.Errorf("%w: version %q has %d bytes", ErrInvalidKeyLength, ver, len(key))
		}
		buf := make([]byte, aes256KeySize)
		copy(buf, key)
		copied[ver] = buf
	}
	if _, ok := copied[activeVersion]; !ok {
		return nil, fmt.Errorf("%w: active version %q not found", ErrUnknownKeyVersion, activeVersion)
	}
	return &EnvelopeCipher{
		activeVersion: activeVersion,
		keks:          copied,
	}, nil
}

// ActiveKeyVersion returns the current KEK version used for new encryptions.
func (c *EnvelopeCipher) ActiveKeyVersion() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.activeVersion
}

// RotateKey registers a new 32-byte KEK and promotes newVersion to be the active encryption version.
// Previous versions remain available for decrypting existing envelopes until retired.
func (c *EnvelopeCipher) RotateKey(newVersion string, newKEK []byte) error {
	if newVersion == "" {
		return ErrUnknownKeyVersion
	}
	if len(newKEK) != aes256KeySize {
		return fmt.Errorf("%w: version %q has %d bytes", ErrInvalidKeyLength, newVersion, len(newKEK))
	}
	buf := make([]byte, aes256KeySize)
	copy(buf, newKEK)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.keks[newVersion] = buf
	c.activeVersion = newVersion
	return nil
}

// RetireKey removes and zeroes an inactive KEK version from memory.
func (c *EnvelopeCipher) RetireKey(version string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if version == c.activeVersion {
		return fmt.Errorf("%w: %q", ErrCannotRetireActiveKey, version)
	}
	k, ok := c.keks[version]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownKeyVersion, version)
	}
	zeroBytes(k)
	delete(c.keks, version)
	return nil
}

// Encrypt generates a fresh random 32-byte DEK, encrypts plaintext with AES-256-GCM (binding aad),
// and wraps the DEK with the active KEK (binding key_version).
func (c *EnvelopeCipher) Encrypt(plaintext, aad []byte) (*EncryptedEnvelope, error) {
	c.mu.RLock()
	ver := c.activeVersion
	kek := c.keks[ver]
	kekCopy := make([]byte, len(kek))
	copy(kekCopy, kek)
	c.mu.RUnlock()
	defer zeroBytes(kekCopy)

	dek := make([]byte, aes256KeySize)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return nil, fmt.Errorf("security: generate dek: %w", err)
	}
	defer zeroBytes(dek)

	wrappedDEK, err := gcmSeal(kekCopy, dek, []byte(ver))
	if err != nil {
		return nil, fmt.Errorf("security: wrap dek: %w", err)
	}
	ciphertext, err := gcmSeal(dek, plaintext, aad)
	if err != nil {
		return nil, fmt.Errorf("security: encrypt payload: %w", err)
	}

	return &EncryptedEnvelope{
		KeyVersion: ver,
		Alg:        EnvelopeAlgAES256GCM,
		WrappedDEK: base64.StdEncoding.EncodeToString(wrappedDEK),
		Ciphertext: base64.StdEncoding.EncodeToString(ciphertext),
	}, nil
}

// Decrypt unwraps the DEK using the KEK matching env.KeyVersion and decrypts the ciphertext.
func (c *EnvelopeCipher) Decrypt(env *EncryptedEnvelope, aad []byte) ([]byte, error) {
	if env == nil || env.KeyVersion == "" || env.WrappedDEK == "" || env.Ciphertext == "" {
		return nil, ErrInvalidEnvelope
	}
	if env.Alg != "" && env.Alg != EnvelopeAlgAES256GCM {
		return nil, fmt.Errorf("%w: unsupported alg %q", ErrInvalidEnvelope, env.Alg)
	}

	c.mu.RLock()
	kek, ok := c.keks[env.KeyVersion]
	var kekCopy []byte
	if ok {
		kekCopy = make([]byte, len(kek))
		copy(kekCopy, kek)
	}
	c.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKeyVersion, env.KeyVersion)
	}
	defer zeroBytes(kekCopy)

	wrappedRaw, err := base64.StdEncoding.DecodeString(env.WrappedDEK)
	if err != nil {
		return nil, fmt.Errorf("%w: decode wrapped_dek: %v", ErrInvalidEnvelope, err)
	}
	ctRaw, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%w: decode ciphertext: %v", ErrInvalidEnvelope, err)
	}

	dek, err := gcmOpen(kekCopy, wrappedRaw, []byte(env.KeyVersion))
	if err != nil {
		return nil, fmt.Errorf("security: unwrap dek: %w", err)
	}
	defer zeroBytes(dek)

	plain, err := gcmOpen(dek, ctRaw, aad)
	if err != nil {
		return nil, fmt.Errorf("security: decrypt payload: %w", err)
	}
	return plain, nil
}

// Rewrap decrypts env and re-encrypts it under the currently active KEK version.
func (c *EnvelopeCipher) Rewrap(env *EncryptedEnvelope, aad []byte) (*EncryptedEnvelope, error) {
	plain, err := c.Decrypt(env, aad)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(plain)
	return c.Encrypt(plain, aad)
}

// EncryptString encrypts plaintext and returns a compact JSON string representation of the envelope.
func (c *EnvelopeCipher) EncryptString(plaintext, aad string) (string, error) {
	env, err := c.Encrypt([]byte(plaintext), []byte(aad))
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(env)
	if err != nil {
		return "", fmt.Errorf("security: marshal envelope: %w", err)
	}
	return string(b), nil
}

// DecryptString parses a JSON envelope string and decrypts it with aad.
func (c *EnvelopeCipher) DecryptString(encoded, aad string) (string, error) {
	var env EncryptedEnvelope
	if err := json.Unmarshal([]byte(encoded), &env); err != nil {
		return "", fmt.Errorf("%w: unmarshal envelope: %v", ErrInvalidEnvelope, err)
	}
	plain, err := c.Decrypt(&env, []byte(aad))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func gcmSeal(key, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, aad), nil
}

func gcmOpen(key, sealed, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(sealed) < ns+gcm.Overhead() {
		return nil, ErrInvalidEnvelope
	}
	nonce := sealed[:ns]
	ct := sealed[ns:]
	return gcm.Open(nil, nonce, ct, aad)
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
