package httpx

import (
	"log"
	"net/http"
)

// AbortStream drops the connection of a response whose body is already being sent. The client then sees
// a failed download instead of a truncated file that looks complete. It never returns.
func AbortStream(what string, err error) {
	log.Printf("[HTTP ERROR] Przerwano wysyłanie (%s): %v", what, err)
	panic(http.ErrAbortHandler)
}
