package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultMaxJSONBytes int64 = 1 << 20 // 1 MiB
)

// WriteJSON encodes payload as UTF-8 JSON with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("[HTTPX] Failed to encode JSON response: %v", err)
	}
}

// WriteError writes a safe JSON error body {"detail": publicMsg} without leaking internal errors.
// If internalErr is non-nil, it is logged server-side.
func WriteError(w http.ResponseWriter, status int, publicMsg string, internalErr ...error) {
	for _, err := range internalErr {
		if err != nil {
			log.Printf("[HTTPX %d] %s: %v", status, publicMsg, err)
		}
	}
	WriteJSON(w, status, map[string]string{"detail": publicMsg})
}

// DecodeJSON enforces a request body byte limit via http.MaxBytesReader and decodes a single JSON object.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxJSONBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return ErrBodyTooLarge
		}
		return err
	}
	// Ensure there is no trailing garbage after the first JSON value
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing data in JSON body")
	}
	return nil
}

var ErrBodyTooLarge = errors.New("request body exceeds maximum allowed size")

// IsValidUUID checks strict canonical RFC 4122 UUID formatting (36 chars: 8-4-4-4-12 hex).
func IsValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// ParseDateYYYYMMDD strictly validates a YYYY-MM-DD calendar date.
func ParseDateYYYYMMDD(s string) (time.Time, bool) {
	if len(s) != 10 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil || t.Format("2006-01-02") != s {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// ParseYearMonth strictly validates a YYYY-MM year and month string.
func ParseYearMonth(s string) (int, int, bool) {
	if len(s) != 7 || s[4] != '-' {
		return 0, 0, false
	}
	y, err1 := strconv.Atoi(s[:4])
	m, err2 := strconv.Atoi(s[5:7])
	if err1 != nil || err2 != nil || y < 1970 || y > 2100 || m < 1 || m > 12 {
		return 0, 0, false
	}
	return y, m, true
}

// ParseYear strictly validates a 4-digit year string.
func ParseYear(s string) (int, bool) {
	if len(s) != 4 {
		return 0, false
	}
	y, err := strconv.Atoi(s)
	if err != nil || y < 1970 || y > 2100 {
		return 0, false
	}
	return y, true
}

// IsBlankParam reports whether a query parameter is empty or JS sentinel ("null", "undefined", "all", "__all__").
func IsBlankParam(s string) bool {
	t := strings.TrimSpace(strings.ToLower(s))
	return t == "" || t == "null" || t == "undefined" || t == "all" || t == "__all__"
}
