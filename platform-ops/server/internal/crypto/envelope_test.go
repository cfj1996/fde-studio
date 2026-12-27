package crypto

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestEnvelopeCipherEncryptDecryptRotateRewrap(t *testing.T) {
	key1, err := GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}
	c, err := NewEnvelopeCipher(key1)
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}

	secret := "sk-live-openai-secret-998877669a2f"
	ct1, ver1, err := c.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if ver1 != 1 {
		t.Fatalf("expected version 1, got %d", ver1)
	}
	if strings.Contains(ct1, secret) || strings.Contains(ct1, "9a2f") {
		t.Fatalf("ciphertext leaked plaintext: %s", ct1)
	}

	// Encrypting the same secret twice must yield distinct ciphertexts (random DEK & nonces).
	ct1b, _, err := c.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt second: %v", err)
	}
	if ct1 == ct1b {
		t.Fatal("expected distinct ciphertexts for identical plaintexts")
	}

	got, err := c.Decrypt(ct1, ver1)
	if err != nil {
		t.Fatalf("Decrypt v1: %v", err)
	}
	if got != secret {
		t.Fatalf("Decrypt mismatch: got %q want %q", got, secret)
	}

	// Rotate to key version 2.
	key2, err := GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey v2: %v", err)
	}
	ver2, err := c.RotateKey(key2)
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if ver2 != 2 || c.CurrentVersion() != 2 {
		t.Fatalf("expected current version 2, got %d / %d", ver2, c.CurrentVersion())
	}

	// Old v1 ciphertext must still decrypt after rotation.
	gotOld, err := c.Decrypt(ct1, ver1)
	if err != nil {
		t.Fatalf("Decrypt v1 after rotation: %v", err)
	}
	if gotOld != secret {
		t.Fatalf("Decrypt v1 after rotation mismatch: got %q", gotOld)
	}

	// Rewrap v1 ciphertext to v2.
	ct2, newVer, err := c.Rewrap(ct1, ver1)
	if err != nil {
		t.Fatalf("Rewrap: %v", err)
	}
	if newVer != 2 {
		t.Fatalf("expected rewrapped version 2, got %d", newVer)
	}
	if !strings.HasPrefix(ct2, "env:v2:") {
		t.Fatalf("expected env:v2 prefix, got %q", ct2)
	}
	gotRewrapped, err := c.Decrypt(ct2, newVer)
	if err != nil {
		t.Fatalf("Decrypt rewrapped v2: %v", err)
	}
	if gotRewrapped != secret {
		t.Fatalf("Decrypt rewrapped mismatch: got %q want %q", gotRewrapped, secret)
	}

	// Version mismatch must fail.
	if _, err := c.Decrypt(ct2, 1); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("expected ErrVersionMismatch, got %v", err)
	}
	// Tampering with ciphertext must fail.
	tampered := ct2[:len(ct2)-2] + "AA"
	if tampered == ct2 {
		tampered = ct2[:len(ct2)-2] + "BB"
	}
	if _, err := c.Decrypt(tampered, 2); err == nil {
		t.Fatal("expected tampered ciphertext decryption to fail")
	}
}

func TestEnvelopeCipherValidationAndConcurrency(t *testing.T) {
	if _, err := NewEnvelopeCipher([]byte("short")); !errors.Is(err, ErrInvalidKeySize) {
		t.Fatalf("expected ErrInvalidKeySize, got %v", err)
	}
	key, _ := GenerateMasterKey()
	c, _ := NewEnvelopeCipher(key)
	if _, err := c.RotateKey([]byte("too-short")); !errors.Is(err, ErrInvalidKeySize) {
		t.Fatalf("expected ErrInvalidKeySize on rotate, got %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ct, ver, err := c.Encrypt("sk-concurrent-secret-abcd")
			if err != nil {
				t.Errorf("Encrypt: %v", err)
				return
			}
			plain, err := c.Decrypt(ct, ver)
			if err != nil || plain != "sk-concurrent-secret-abcd" {
				t.Errorf("Decrypt failed: plain=%q err=%v", plain, err)
			}
		}()
	}
	wg.Wait()
}

func TestMaskSecret(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"short", "***"},
		{"12345678", "***"},
		{"sk-proj-1234567890abcdef9a2f", "sk-...9a2f"},
		{"tgw_abcdef12345678909a2f", "tgw_...9a2f"},
		{"AIzaSyD1234567890abcd", "AI...abcd"},
	}
	for _, tc := range cases {
		got := MaskSecret(tc.in)
		if got != tc.want {
			t.Errorf("MaskSecret(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if len(tc.in) > 8 && got == tc.in {
			t.Errorf("MaskSecret(%q) returned plaintext!", tc.in)
		}
	}
}

func TestHashAndVerifyToken(t *testing.T) {
	tok, err := GeneratePrefixedToken("tgw_", 16)
	if err != nil {
		t.Fatalf("GeneratePrefixedToken: %v", err)
	}
	if !strings.HasPrefix(tok, "tgw_") {
		t.Fatalf("expected prefix tgw_, got %q", tok)
	}
	h := HashToken(tok)
	if h == tok || len(h) != 64 {
		t.Fatalf("unexpected hash: %q", h)
	}
	if !VerifyTokenHash(tok, h) {
		t.Fatal("expected VerifyTokenHash to succeed")
	}
	if VerifyTokenHash(tok+"x", h) {
		t.Fatal("expected VerifyTokenHash to reject altered token")
	}
}
