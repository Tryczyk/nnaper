package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriodSeconds = 30
	totpDigits        = 6
	backupCodeCount   = 8
)

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret generates a random 160-bit Base32 secret compatible with RFC 6238 TOTP.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base32NoPad.EncodeToString(buf), nil
}

// BuildOtpAuthURI builds a standard otpauth://totp URI for authenticator apps.
func BuildOtpAuthURI(issuer, account, secret string) string {
	label := url.PathEscape(fmt.Sprintf("%s:%s", issuer, account))
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

// GenerateTOTPCode computes the 6-digit RFC 6238 SHA1 TOTP code for secret at timestamp ts.
func GenerateTOTPCode(secret string, ts time.Time) (string, error) {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := base32NoPad.DecodeString(normalized)
	if err != nil {
		return "", fmt.Errorf("invalid base32 secret: %w", err)
	}
	counter := uint64(ts.UTC().Unix() / totpPeriodSeconds)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)

	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	binCode := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])

	mod := uint32(1)
	for i := 0; i < totpDigits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%06d", binCode%mod), nil
}

// VerifyTOTPCode verifies a 6-digit code against now within [-1, 0, +1] 30-second windows.
func VerifyTOTPCode(secret, code string, now time.Time) bool {
	cleanCode := normalizeCodeInput(code)
	if len(cleanCode) != totpDigits || strings.TrimSpace(secret) == "" {
		return false
	}
	for _, c := range cleanCode {
		if c < '0' || c > '9' {
			return false
		}
	}
	for _, stepOffset := range []int64{-1, 0, 1} {
		targetTS := now.Add(time.Duration(stepOffset*totpPeriodSeconds) * time.Second)
		expected, err := GenerateTOTPCode(secret, targetTS)
		if err != nil {
			return false
		}
		if subtle.ConstantTimeCompare([]byte(cleanCode), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

// GenerateBackupCodes generates one-time recovery codes (XXXX-XXXX) and their SHA-256 hex hashes.
func GenerateBackupCodes(count int) ([]string, []string, error) {
	if count <= 0 {
		count = backupCodeCount
	}
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	plain := make([]string, 0, count)
	hashes := make([]string, 0, count)
	raw := make([]byte, 8)
	for i := 0; i < count; i++ {
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		var b strings.Builder
		for j := 0; j < 8; j++ {
			if j == 4 {
				b.WriteByte('-')
			}
			b.WriteByte(alphabet[int(raw[j])%len(alphabet)])
		}
		code := b.String()
		plain = append(plain, code)
		hashes = append(hashes, hashBackupCode(code))
	}
	return plain, hashes, nil
}

func normalizeCodeInput(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "-", "")
	return strings.ToUpper(s)
}

func hashBackupCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeCodeInput(code)))
	return hex.EncodeToString(sum[:])
}

func consumeBackupCode(hashes []string, candidate string) (bool, []string) {
	clean := normalizeCodeInput(candidate)
	if len(clean) < 6 {
		return false, hashes
	}
	candHash := hashBackupCode(clean)
	matchedIdx := -1
	for i, h := range hashes {
		if subtle.ConstantTimeCompare([]byte(candHash), []byte(h)) == 1 && matchedIdx == -1 {
			matchedIdx = i
		}
	}
	if matchedIdx == -1 {
		return false, hashes
	}
	next := make([]string, 0, len(hashes)-1)
	for i, h := range hashes {
		if i != matchedIdx {
			next = append(next, h)
		}
	}
	return true, next
}
