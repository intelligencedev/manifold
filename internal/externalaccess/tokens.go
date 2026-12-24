package externalaccess

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const tokenPrefix = "mf1"

var errInvalidTokenFormat = errors.New("invalid token format")

// GeneratedToken contains the one-time plaintext token alongside its stored lookup metadata.
type GeneratedToken struct {
	LookupID   string
	SecretHash string
	Plaintext  string
}

// GenerateToken creates a high-entropy opaque bearer credential (`mf1.<uuid>.<32-byte-secret>`).
func GenerateToken() (GeneratedToken, error) {
	lookupID := uuid.NewString()
	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		return GeneratedToken{}, fmt.Errorf("externalaccess: generate secret: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(secretBytes)
	plaintext := tokenPrefix + "." + lookupID + "." + secret
	return GeneratedToken{
		LookupID:   lookupID,
		SecretHash: hashSecret(secret),
		Plaintext:  plaintext,
	}, nil
}

// ParseToken splits an opaque token into its lookup ID and secret component.
func ParseToken(raw string) (lookupID, secret string, err error) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 3 || parts[0] != tokenPrefix {
		return "", "", errInvalidTokenFormat
	}
	if _, err := uuid.Parse(parts[1]); err != nil {
		return "", "", errInvalidTokenFormat
	}
	if len(parts[2]) < 32 {
		return "", "", errInvalidTokenFormat
	}
	return parts[1], parts[2], nil
}

// VerifySecret compares a presented secret against its hex-encoded SHA-256 digest in constant time.
func VerifySecret(secret, expectedHexHash string) bool {
	got := hashSecret(secret)
	if len(got) != len(expectedHexHash) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(expectedHexHash)) == 1
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// RequestDigest returns a stable SHA-256 hex digest of normalized request payload bytes.
func RequestDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
