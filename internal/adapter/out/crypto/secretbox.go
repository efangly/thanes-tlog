// Package crypto provides AES-256-GCM encryption for secrets stored at rest (Wi-Fi passwords).
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"foam/internal/port"
)

type Box struct{ aead cipher.AEAD }

var _ port.SecretBox = (*Box)(nil)

// New takes a base64-encoded 32-byte key.
func New(b64key string) (*Box, error) {
	key, err := base64.StdEncoding.DecodeString(b64key)
	if err != nil || len(key) != 32 {
		return nil, errors.New("secret key must be base64 of exactly 32 bytes")
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// NewDerived derives the key from a passphrase (SHA-256, domain separated).
// Fallback for when no dedicated SECRET_KEY is set.
func NewDerived(passphrase string) (*Box, error) {
	k := sha256.Sum256([]byte("foam/wifi-secretbox/v1:" + passphrase))
	return New(base64.StdEncoding.EncodeToString(k[:]))
}

func (b *Box) Encrypt(plain string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b.aead.Seal(nonce, nonce, []byte(plain), nil)), nil
}

func (b *Box) Decrypt(enc string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return "", fmt.Errorf("ciphertext too short")
	}
	out, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	return string(out), err
}
