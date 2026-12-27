package security

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func randomKey32(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatalf("rand.Read error = %v", err)
	}
	return k
}

func TestEnvelopeCipher_EncryptDecryptRoundTrip(t *testing.T) {
	kek1 := randomKey32(t)
	cipher, err := NewEnvelopeCipher("v1", map[string][]byte{"v1": kek1})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher() error = %v", err)
	}

	secret := []byte("super-secret-java-hmac-key-998877")
	aad := []byte("connector:wms-api")

	env, err := cipher.Encrypt(secret, aad)
	if err != nil {
		t.Fatalf("Encrypt() error = %v", err)
	}
	if env.KeyVersion != "v1" {
		t.Fatalf("expected key_version v1, got %q", env.KeyVersion)
	}
	if env.Alg != EnvelopeAlgAES256GCM {
		t.Fatalf("expected alg %q, got %q", EnvelopeAlgAES256GCM, env.Alg)
	}
	if strings.Contains(env.Ciphertext, string(secret)) || strings.Contains(env.WrappedDEK, string(secret)) {
		t.Fatalf("plaintext leaked into encrypted envelope")
	}

	got, err := cipher.Decrypt(env, aad)
	if err != nil {
		t.Fatalf("Decrypt() error = %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatalf("decrypted mismatch: got %q, want %q", got, secret)
	}

	// Wrong AAD must fail.
	if _, err := cipher.Decrypt(env, []byte("connector:other-api")); err == nil {
		t.Fatalf("expected Decrypt to fail with mismatched AAD")
	}

	// Tampered ciphertext must fail.
	tampered := *env
	rawCT, _ := base64.StdEncoding.DecodeString(tampered.Ciphertext)
	rawCT[len(rawCT)-1] ^= 0xFF
	tampered.Ciphertext = base64.StdEncoding.EncodeToString(rawCT)
	if _, err := cipher.Decrypt(&tampered, aad); err == nil {
		t.Fatalf("expected Decrypt to fail on tampered ciphertext")
	}
}

func TestEnvelopeCipher_KeyVersionRotationAndRewrap(t *testing.T) {
	kek1 := randomKey32(t)
	kek2 := randomKey32(t)

	cipher, err := NewEnvelopeCipher("v1", map[string][]byte{"v1": kek1})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher() error = %v", err)
	}

	aad := []byte("connector:mall-api")
	envV1, err := cipher.Encrypt([]byte("oss-access-secret"), aad)
	if err != nil {
		t.Fatalf("Encrypt(v1) error = %v", err)
	}

	if err := cipher.RotateKey("v2", kek2); err != nil {
		t.Fatalf("RotateKey(v2) error = %v", err)
	}
	if cipher.ActiveKeyVersion() != "v2" {
		t.Fatalf("expected active version v2, got %q", cipher.ActiveKeyVersion())
	}

	// Old v1 envelope still decrypts.
	plain, err := cipher.Decrypt(envV1, aad)
	if err != nil || string(plain) != "oss-access-secret" {
		t.Fatalf("Decrypt(v1 after rotation) = (%q, %v)", plain, err)
	}

	// Rewrap moves envelope to v2.
	envV2, err := cipher.Rewrap(envV1, aad)
	if err != nil {
		t.Fatalf("Rewrap() error = %v", err)
	}
	if envV2.KeyVersion != "v2" {
		t.Fatalf("expected rewrapped key_version v2, got %q", envV2.KeyVersion)
	}

	// Cannot retire active key v2.
	if err := cipher.RetireKey("v2"); err == nil {
		t.Fatalf("expected error retiring active key version")
	}

	// Retire old v1 key.
	if err := cipher.RetireKey("v1"); err != nil {
		t.Fatalf("RetireKey(v1) error = %v", err)
	}

	// Rewrapped v2 envelope still decrypts; old v1 fails with ErrUnknownKeyVersion.
	plain2, err := cipher.Decrypt(envV2, aad)
	if err != nil || string(plain2) != "oss-access-secret" {
		t.Fatalf("Decrypt(v2 after retire v1) = (%q, %v)", plain2, err)
	}
	if _, err := cipher.Decrypt(envV1, aad); !errors.Is(err, ErrUnknownKeyVersion) {
		t.Fatalf("expected ErrUnknownKeyVersion for retired v1, got %v", err)
	}
}

func TestEnvelopeCipher_RejectsInvalidKEKLength(t *testing.T) {
	if _, err := NewEnvelopeCipher("v1", map[string][]byte{"v1": []byte("too-short")}); !errors.Is(err, ErrInvalidKeyLength) {
		t.Fatalf("expected ErrInvalidKeyLength, got %v", err)
	}
	if _, err := NewEnvelopeCipher("missing", map[string][]byte{"v1": randomKey32(t)}); !errors.Is(err, ErrUnknownKeyVersion) {
		t.Fatalf("expected ErrUnknownKeyVersion, got %v", err)
	}
}

func TestEnvelopeCipher_StringHelpersAndConcurrency(t *testing.T) {
	cipher, err := NewEnvelopeCipher("v1", map[string][]byte{"v1": randomKey32(t)})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher() error = %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			enc, err := cipher.EncryptString("service-password-123", "svc:finance")
			if err != nil {
				t.Errorf("EncryptString() error = %v", err)
				return
			}
			dec, err := cipher.DecryptString(enc, "svc:finance")
			if err != nil {
				t.Errorf("DecryptString() error = %v", err)
				return
			}
			if dec != "service-password-123" {
				t.Errorf("got %q, want service-password-123", dec)
			}
		}()
	}
	wg.Wait()
}

func TestSanitizer_StripsAuthHeadersAndCookies(t *testing.T) {
	s := NewSanitizer()
	orig := http.Header{}
	orig.Set("Authorization", "Bearer eyJhbGciOiJSUzI1NiJ9.secret.sig")
	orig.Set("X-Hub-Sig", "sha256=abcdef0123456789")
	orig.Set("Cookie", "session_id=topsecret")
	orig.Set("Set-Cookie", "sid=xyz; HttpOnly")
	orig.Set("X-Hub-Trace-Id", "trace-12345")
	orig.Set("Content-Type", "application/json")

	clean := s.SanitizeHeaders(orig)

	for _, sensitive := range []string{"Authorization", "X-Hub-Sig", "Cookie", "Set-Cookie"} {
		if clean.Get(sensitive) != RedactedPlaceholder {
			t.Fatalf("expected header %s redacted, got %q", sensitive, clean.Get(sensitive))
		}
	}
	if clean.Get("X-Hub-Trace-Id") != "trace-12345" {
		t.Fatalf("expected trace header preserved, got %q", clean.Get("X-Hub-Trace-Id"))
	}
	// Original headers must not be mutated.
	if orig.Get("Authorization") == RedactedPlaceholder {
		t.Fatalf("original headers were mutated")
	}
}

func TestSanitizer_RedactsSecretsAndMasksPIIInMaps(t *testing.T) {
	s := NewSanitizer()
	orig := map[string]any{
		"order_id":      "ORD-2026",
		"authorization": "Bearer secret-jwt-token",
		"x-hub-sig":     "sha256=deadbeef",
		"cookie":        "JSESSIONID=999",
		"client_secret": "shhh-secret",
		"buyer_phone":   "13812345678",
		"id_card":       "11010119900101123X",
		"contact_email": "alice.wang@enterprise.com",
		"nested": map[string]any{
			"password": "db-password-1",
			"note":     "call 13987654321 or check ID 310101198812120012",
		},
	}

	clean := s.SanitizeMap(orig)

	for _, k := range []string{"authorization", "x-hub-sig", "cookie", "client_secret"} {
		if clean[k] != RedactedPlaceholder {
			t.Fatalf("expected %s redacted, got %v", k, clean[k])
		}
	}
	if clean["buyer_phone"] != "138****5678" {
		t.Fatalf("expected masked phone 138****5678, got %v", clean["buyer_phone"])
	}
	if clean["id_card"] != "110101********123X" {
		t.Fatalf("expected masked id_card 110101********123X, got %v", clean["id_card"])
	}
	if clean["contact_email"] != "a***@enterprise.com" {
		t.Fatalf("expected masked email a***@enterprise.com, got %v", clean["contact_email"])
	}
	nested := clean["nested"].(map[string]any)
	if nested["password"] != RedactedPlaceholder {
		t.Fatalf("expected nested password redacted, got %v", nested["password"])
	}
	note := nested["note"].(string)
	if strings.Contains(note, "13987654321") || strings.Contains(note, "310101198812120012") {
		t.Fatalf("raw PII leaked in nested note: %q", note)
	}
	if !strings.Contains(note, "139****4321") || !strings.Contains(note, "310101********0012") {
		t.Fatalf("expected masked PII in nested note, got %q", note)
	}

	// Original map must not be mutated.
	if orig["buyer_phone"] != "13812345678" || orig["client_secret"] != "shhh-secret" {
		t.Fatalf("original map was mutated")
	}
}

func TestSanitizer_SanitizeStringAndSlogHandler(t *testing.T) {
	s := NewSanitizer()
	raw := "upstream failed: Authorization: Bearer eyJabc.def.ghi X-Hub-Sig: sha256=123456abcdef Cookie: sid=xyz phone=13800138000 id=110101199001011234"
	clean := s.SanitizeString(raw)

	for _, forbidden := range []string{"eyJabc.def.ghi", "123456abcdef", "sid=xyz", "13800138000", "110101199001011234"} {
		if strings.Contains(clean, forbidden) {
			t.Fatalf("forbidden secret/PII %q leaked in sanitized string: %q", forbidden, clean)
		}
	}

	var buf bytes.Buffer
	base := slog.NewJSONHandler(&buf, nil)
	logger := slog.New(NewSanitizingSlogHandler(base, s))
	logger.Info("audit event",
		slog.String("authorization", "Bearer secret-token"),
		slog.String("buyer_phone", "13800138000"),
		slog.String("msg_detail", "user 13911112222 token Bearer tok_999"),
	)

	logged := buf.String()
	for _, forbidden := range []string{"secret-token", "13800138000", "13911112222", "tok_999"} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("forbidden secret/PII %q leaked into slog output: %s", forbidden, logged)
		}
	}
	if !strings.Contains(logged, "138****8000") {
		t.Fatalf("expected masked phone in slog output: %s", logged)
	}
}
