package callback

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

const (
	aesBlockSize      = 32 // WeCom uses 32-byte PKCS#7 padding blocks
	randomPrefixBytes = 16
	msgLenHeaderBytes = 4
)

var (
	ErrInvalidEncodingAESKey = errors.New("callback: invalid encoding_aes_key (expected 43 base64 chars)")
	ErrInvalidSignature      = errors.New("callback: invalid message signature")
	ErrInvalidCiphertext     = errors.New("callback: invalid ciphertext payload")
	ErrInvalidPadding        = errors.New("callback: invalid PKCS#7 padding")
	ErrReceiveIDMismatch     = errors.New("callback: decrypted receive_id does not match corp_id")
)

// ComputeSignature computes the WeCom SHA1 signature over sorted non-empty fields:
// token, timestamp, nonce, and optional encrypt string.
func ComputeSignature(token, timestamp, nonce, encrypt string) string {
	parts := []string{token, timestamp, nonce}
	if encrypt != "" {
		parts = append(parts, encrypt)
	}
	sort.Strings(parts)
	h := sha1.Sum([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(h[:])
}

// VerifySignature verifies a WeCom msg_signature using constant-time comparison.
func VerifySignature(token, timestamp, nonce, encrypt, expectedSig string) bool {
	if token == "" || timestamp == "" || nonce == "" || expectedSig == "" {
		return false
	}
	computed := ComputeSignature(token, timestamp, nonce, encrypt)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(strings.ToLower(strings.TrimSpace(expectedSig)))) == 1
}

// Cryptor implements WeCom's AES-256-CBC message encryption/decryption (WXBizMsgCrypt).
type Cryptor struct {
	token     string
	corpID    string
	aesKey    []byte
	iv        []byte
	randBytes io.Reader
}

// NewCryptor constructs a WeCom WXBizMsgCrypt-compatible cryptor from a 43-char EncodingAESKey.
func NewCryptor(token, encodingAESKey, corpID string) (*Cryptor, error) {
	if len(encodingAESKey) != 43 {
		return nil, ErrInvalidEncodingAESKey
	}
	rawKey, err := base64.StdEncoding.DecodeString(encodingAESKey + "=")
	if err != nil || len(rawKey) != 32 {
		return nil, ErrInvalidEncodingAESKey
	}
	iv := make([]byte, aes.BlockSize)
	copy(iv, rawKey[:aes.BlockSize])
	return &Cryptor{
		token:     token,
		corpID:    corpID,
		aesKey:    rawKey,
		iv:        iv,
		randBytes: rand.Reader,
	}, nil
}

// Encrypt encrypts plaintext into WeCom's base64 AES-256-CBC format.
func (c *Cryptor) Encrypt(plaintext []byte) (string, error) {
	prefix := make([]byte, randomPrefixBytes)
	if _, err := io.ReadFull(c.randBytes, prefix); err != nil {
		return "", fmt.Errorf("callback: random prefix: %w", err)
	}

	var lenBuf [msgLenHeaderBytes]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(plaintext)))

	buf := make([]byte, 0, randomPrefixBytes+msgLenHeaderBytes+len(plaintext)+len(c.corpID)+aesBlockSize)
	buf = append(buf, prefix...)
	buf = append(buf, lenBuf[:]...)
	buf = append(buf, plaintext...)
	buf = append(buf, []byte(c.corpID)...)

	padded := pkcs7Pad(buf, aesBlockSize)
	block, err := aes.NewCipher(c.aesKey)
	if err != nil {
		return "", err
	}
	ciphertext := make([]byte, len(padded))
	mode := cipher.NewCBCEncrypter(block, c.iv)
	mode.CryptBlocks(ciphertext, padded)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// Decrypt decrypts a base64 WeCom AES-256-CBC payload and verifies CorpID.
func (c *Cryptor) Decrypt(encryptedBase64 string) ([]byte, error) {
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encryptedBase64))
	if err != nil || len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, ErrInvalidCiphertext
	}

	block, err := aes.NewCipher(c.aesKey)
	if err != nil {
		return nil, err
	}
	plainPadded := make([]byte, len(ciphertext))
	mode := cipher.NewCBCDecrypter(block, c.iv)
	mode.CryptBlocks(plainPadded, ciphertext)

	plain, err := pkcs7Unpad(plainPadded, aesBlockSize)
	if err != nil {
		return nil, err
	}
	if len(plain) < randomPrefixBytes+msgLenHeaderBytes {
		return nil, ErrInvalidCiphertext
	}

	msgLen := binary.BigEndian.Uint32(plain[randomPrefixBytes : randomPrefixBytes+msgLenHeaderBytes])
	msgStart := randomPrefixBytes + msgLenHeaderBytes
	msgEnd := msgStart + int(msgLen)
	if msgEnd < msgStart || msgEnd > len(plain) {
		return nil, ErrInvalidCiphertext
	}

	receiveID := string(plain[msgEnd:])
	if c.corpID != "" && receiveID != c.corpID {
		return nil, ErrReceiveIDMismatch
	}
	out := make([]byte, msgLen)
	copy(out, plain[msgStart:msgEnd])
	return out, nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padLen := blockSize - (len(data) % blockSize)
	if padLen == 0 {
		padLen = blockSize
	}
	pad := bytes.Repeat([]byte{byte(padLen)}, padLen)
	return append(data, pad...)
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 {
		return nil, ErrInvalidPadding
	}
	padLen := int(data[len(data)-1])
	if padLen <= 0 || padLen > blockSize || padLen > len(data) {
		return nil, ErrInvalidPadding
	}
	for i := len(data) - padLen; i < len(data); i++ {
		if int(data[i]) != padLen {
			return nil, ErrInvalidPadding
		}
	}
	return data[:len(data)-padLen], nil
}
