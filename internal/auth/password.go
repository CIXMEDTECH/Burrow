// Package auth handles passwords, app passwords, two-step verification and
// brute-force protection for every protocol.
package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// MinPasswordLength is the minimum length of a mailbox password.
const MinPasswordLength = 10

// ErrWeakPassword is returned for passwords that are too short.
var ErrWeakPassword = errors.New("password must be at least 10 characters")

// CheckStrength validates a new password.
func CheckStrength(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return ErrWeakPassword
	}
	return nil
}

// HashPassword hashes a password with bcrypt.
func HashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(h), err
}

// dummyHash makes failed lookups take as long as real ones.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("burrow-dummy-password"), bcrypt.DefaultCost)

// VerifyPassword checks a password against a bcrypt hash. An empty hash
// never matches but still costs the same time.
func VerifyPassword(hash, pw string) bool {
	if hash == "" {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(pw))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// HashAppPassword hashes a generated app password. App passwords are long
// and random, so a fast hash is enough.
func HashAppPassword(pw string) string {
	pw = normalizeAppPassword(pw)
	sum := sha256.Sum256([]byte(pw))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// VerifyAppPassword compares an app password with its hash.
func VerifyAppPassword(hash, pw string) bool {
	return subtle.ConstantTimeCompare([]byte(hash), []byte(HashAppPassword(pw))) == 1
}

func normalizeAppPassword(pw string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(pw))
}
