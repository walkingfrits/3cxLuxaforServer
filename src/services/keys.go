package services

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// GenerateKey returns a new random API key (shown once to the admin).
func GenerateKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// HashKey returns the stored form of an API key. SHA-256 is sufficient
// because the keys are long random values, not human passwords.
func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}
