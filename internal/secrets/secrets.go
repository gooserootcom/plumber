// Package secrets encrypts secret values at rest (AES-256-GCM) and masks them in logs.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"sort"
	"strings"
)

// Box encrypts and decrypts values with a master key.
type Box struct{ aead cipher.AEAD }

// LoadOrCreateKey reads a base64 key file, creating it (0600) if missing.
func LoadOrCreateKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(k) != 32 {
			return nil, errors.New("invalid master key file " + path)
		}
		return k, nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(k)), 0o600); err != nil {
		return nil, err
	}
	return k, nil
}

// KeyFromPassphrase derives a key from GOOSE_MASTER_KEY-style input.
func KeyFromPassphrase(p string) []byte {
	if k, err := base64.StdEncoding.DecodeString(p); err == nil && len(k) == 32 {
		return k
	}
	h := sha256.Sum256([]byte(p))
	return h[:]
}

// New builds a Box from a 32-byte key.
func New(key []byte) (*Box, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &Box{aead: g}, nil
}

// Seal encrypts plaintext to base64.
func (b *Box) Seal(plain string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b.aead.Seal(nonce, nonce, []byte(plain), nil)), nil
}

// Open decrypts a Seal output.
func (b *Box) Open(enc string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return "", errors.New("ciphertext too short")
	}
	out, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	return string(out), err
}

// Masker replaces secret values in text with ****.
type Masker struct{ values []string }

// NewMasker builds a masker; values shorter than 4 chars are ignored to avoid noise.
// Each value is also masked line-by-line so multi-line secrets (keys) never leak.
func NewMasker(values []string) *Masker {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if len(v) >= 4 && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, v := range values {
		add(v)
		if strings.Contains(v, "\n") {
			for _, l := range strings.Split(v, "\n") {
				add(l)
			}
		}
		add(base64.StdEncoding.EncodeToString([]byte(v)))
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return &Masker{values: out}
}

// Mask redacts all known values.
func (m *Masker) Mask(s string) string {
	if m == nil {
		return s
	}
	for _, v := range m.values {
		if strings.Contains(s, v) {
			s = strings.ReplaceAll(s, v, "****")
		}
	}
	return s
}
