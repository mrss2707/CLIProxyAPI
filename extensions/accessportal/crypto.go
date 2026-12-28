package accessportal

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/MoeForge/moego/base64"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const (
	apiTokenRandomBytes     = 24
	sessionTokenRandomBytes = 32
	inviteAlphabet          = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	minPasswordBytes        = 8
	maxPasswordBytes        = 72
)

// NewTokenID returns a new opaque token identifier (ap_tok_<uuid>).
func NewTokenID() string {
	return TokenIDPrefix + uuid.NewString()
}

// GenerateAPIToken creates a new sk-sm-<48 hex> token, its SHA-256 hex digest, and display prefix.
func GenerateAPIToken() (raw string, hash string, prefix string, err error) {
	buf := make([]byte, apiTokenRandomBytes)
	if _, errRand := rand.Read(buf); errRand != nil {
		return "", "", "", fmt.Errorf("generate api token: %w", errRand)
	}
	raw = TokenPrefix + hex.EncodeToString(buf)
	hash = HashToken(raw)
	prefix = FormatTokenPrefix(raw)
	return raw, hash, prefix, nil
}

// FormatTokenPrefix formats an API token as sk-sm-<first4>...<last4>.
func FormatTokenPrefix(raw string) string {
	trimmed := strings.TrimSpace(raw)
	body := strings.TrimPrefix(trimmed, TokenPrefix)
	if len(body) <= 8 {
		return trimmed
	}
	return TokenPrefix + body[:4] + "..." + body[len(body)-4:]
}

// GenerateSessionToken creates a 32-byte random session token encoded with RawURLEncoding and its SHA-256 hash.
func GenerateSessionToken() (raw string, hash string, err error) {
	buf := make([]byte, sessionTokenRandomBytes)
	if _, errRand := rand.Read(buf); errRand != nil {
		return "", "", fmt.Errorf("generate session token: %w", errRand)
	}
	raw = base64.RawURLEncoding.EncodeToString(buf)
	hash = HashToken(raw)
	return raw, hash, nil
}

// HashToken returns the lowercase SHA-256 hex digest of a raw token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// GenerateInviteCode generates an invite code in the form SM-XXXX-XXXX.
func GenerateInviteCode() (string, error) {
	maxIdx := big.NewInt(int64(len(inviteAlphabet)))
	chars := make([]byte, 8)
	for i := range chars {
		n, errRand := rand.Int(rand.Reader, maxIdx)
		if errRand != nil {
			return "", fmt.Errorf("generate invite code: %w", errRand)
		}
		chars[i] = inviteAlphabet[n.Int64()]
	}
	return InviteCodePrefix + string(chars[:4]) + "-" + string(chars[4:]), nil
}

// HashPassword validates bcrypt byte-length bounds (8..72 bytes) and hashes the password.
func HashPassword(pw string) (string, error) {
	pwBytes := []byte(pw)
	if len(pwBytes) < minPasswordBytes {
		return "", fmt.Errorf("%w: password must be at least %d bytes", ErrInvalidInput, minPasswordBytes)
	}
	if len(pwBytes) > maxPasswordBytes {
		return "", fmt.Errorf("%w: password must be at most %d bytes", ErrInvalidInput, maxPasswordBytes)
	}
	hashed, errHash := bcrypt.GenerateFromPassword(pwBytes, bcrypt.DefaultCost)
	if errHash != nil {
		return "", fmt.Errorf("hash password: %w", errHash)
	}
	return string(hashed), nil
}

// VerifyPassword checks whether pw matches the stored bcrypt hash.
func VerifyPassword(hash, pw string) bool {
	if hash == "" || pw == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

var dummyPasswordHash = sync.OnceValue(func() string {
	hash, errHash := bcrypt.GenerateFromPassword([]byte("accessportal-dummy-password"), bcrypt.DefaultCost)
	if errHash != nil {
		return ""
	}
	return string(hash)
})

// ConstantTimeEqualHex compares two hex digests in constant time.
func ConstantTimeEqualHex(a, b string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
