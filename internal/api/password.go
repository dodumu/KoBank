package api

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"
)

// Deliberately slow, so that guessing stolen hashes is expensive.
const iterations = 600_000

// hashPassword returns "salt$key". The password itself is never stored.
func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt) // random per user, so equal passwords get different hashes
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return enc.EncodeToString(salt) + "$" + enc.EncodeToString(key), nil
}

func checkPassword(stored, password string) bool {
	saltText, keyText, found := strings.Cut(stored, "$")
	if !found {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(saltText)
	want, err2 := base64.RawStdEncoding.DecodeString(keyText)
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	// Takes the same time whether the first byte differs or the last.
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
