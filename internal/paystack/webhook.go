package paystack

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Older messages are rejected, so a captured webhook cannot be replayed later.
const tolerance = 5 * time.Minute

// ValidSignature checks a "Paystack-Signature: t=...,v1=keyID:hex" header.
func ValidSignature(secret, header string, body []byte, now time.Time) bool {
	var timestamp string
	var signatures []string
	for _, part := range strings.Split(header, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch name {
		case "t":
			timestamp = value
		case "v1": // there are two while a secret is being rotated
			if _, sig, found := strings.Cut(value, ":"); found {
				signatures = append(signatures, sig)
			}
		}
	}

	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || secret == "" || now.Sub(time.Unix(seconds, 0)).Abs() > tolerance {
		return false
	}

	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)

	for _, sig := range signatures {
		got, err := hex.DecodeString(sig)
		if err == nil && hmac.Equal(got, want) { // constant-time comparison
			return true
		}
	}
	return false
}
