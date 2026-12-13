package crypto

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestRoundTripAndTamper(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	b, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := b.Encrypt("wifi-pass")
	enc2, _ := b.Encrypt("wifi-pass")
	if enc == enc2 || strings.Contains(enc, "wifi-pass") {
		t.Error("ciphertext must be randomised and not contain the plaintext")
	}
	if got, err := b.Decrypt(enc); err != nil || got != "wifi-pass" {
		t.Errorf("round trip: %q %v", got, err)
	}
	raw, _ := base64.StdEncoding.DecodeString(enc)
	raw[len(raw)-1] ^= 1
	if _, err := b.Decrypt(base64.StdEncoding.EncodeToString(raw)); err == nil {
		t.Error("tampered ciphertext must fail")
	}
	if _, err := New("short"); err == nil {
		t.Error("bad key must be rejected")
	}
}
