package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"golang.org/x/crypto/pbkdf2"
	"strconv"
	"strings"
)

func HashPassword(password string) string {
	saltBytes := make([]byte, 16)
	if _, err := rand.Read(saltBytes); err != nil {
		panic(fmt.Sprintf("crypto/rand failed generating password salt: %v", err))
	}
	salt := hex.EncodeToString(saltBytes)
	key := pbkdf2.Key([]byte(password), []byte(salt), pbkdf2CurrentIterations, 32, sha256.New)
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s", pbkdf2CurrentIterations, salt, hex.EncodeToString(key))
}

func VerifyPassword(password, hashed string) bool {
	if hashed == "" || hashed == "placeholder_hash" || len(password) > maxPasswordLen {
		return false
	}
	parts := strings.Split(hashed, "$")
	switch len(parts) {
	case 4:
		// Versioned format: pbkdf2_sha256$<iterations>$<salt>$<hashHex>
		if parts[0] != "pbkdf2_sha256" {
			return false
		}
		iters, err := strconv.Atoi(parts[1])
		if err != nil || iters < 10000 || iters > 5000000 {
			return false
		}
		salt := parts[2]
		expectedHex := parts[3]
		if salt == "" || expectedHex == "" {
			return false
		}
		key := pbkdf2.Key([]byte(password), []byte(salt), iters, 32, sha256.New)
		actualHex := hex.EncodeToString(key)
		return subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) == 1
	case 2:
		// Legacy format: <salt>$<hashHex> (100,000 iterations)
		salt := parts[0]
		expectedHex := parts[1]
		if salt == "" || expectedHex == "" {
			return false
		}
		key := pbkdf2.Key([]byte(password), []byte(salt), pbkdf2LegacyIterations, 32, sha256.New)
		actualHex := hex.EncodeToString(key)
		return subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) == 1
	default:
		return false
	}
}

func NeedsRehash(hashed string) bool {
	return !strings.HasPrefix(hashed, fmt.Sprintf("pbkdf2_sha256$%d$", pbkdf2CurrentIterations))
}

func GenerateToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand failed generating token: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func HashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func validatePassword(password string) string {
	if len(password) < minPasswordLen {
		return fmt.Sprintf("Hasło musi mieć co najmniej %d znaków.", minPasswordLen)
	}
	if len(password) > maxPasswordLen {
		return fmt.Sprintf("Hasło nie może przekraczać %d znaków.", maxPasswordLen)
	}
	return ""
}

func validateEmail(email string) bool {
	if len(email) > 254 {
		return false
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	domain := email[at+1:]
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

func validateAvatarURL(raw string) bool {
	if raw == "" {
		return true
	}
	if strings.HasPrefix(raw, "data:image/png;base64,") ||
		strings.HasPrefix(raw, "data:image/jpeg;base64,") ||
		strings.HasPrefix(raw, "data:image/webp;base64,") {
		return len(raw) <= maxAvatarDataURLLen
	}
	if strings.HasPrefix(raw, "https://") && len(raw) <= 2048 && !strings.ContainsAny(raw, " \t\r\n\"'<>") {
		return true
	}
	return false
}
