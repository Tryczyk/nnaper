package httpx

import (
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// NewLogger tworzy ustrukturyzowany logger slog (json lub text).
func NewLogger(format string) *slog.Logger {
	return NewLoggerWithWriter(format, os.Stdout)
}

// NewLoggerWithWriter tworzy logger slog piszący do wskazanego io.Writer.
func NewLoggerWithWriter(format string, w io.Writer) *slog.Logger {
	if w == nil {
		w = os.Stdout
	}
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if strings.EqualFold(strings.TrimSpace(format), "json") {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(p []byte) (int, error) {
	n, err := sr.ResponseWriter.Write(p)
	sr.bytes += n
	return n, err
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// SlogRequestLogger loguje ustrukturyzowane zdarzenia HTTP bez parametrów query string,
// nagłówków autoryzacyjnych ani treści żądań mogących zawierać dane wrażliwe.
func SlogRequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = NewLogger("text")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)

			durMs := float64(time.Since(start).Microseconds()) / 1000.0
			reqID := middleware.GetReqID(r.Context())
			if reqID == "" {
				reqID = strings.TrimSpace(r.Header.Get("X-Request-ID"))
			}

			logger.Info("http_request",
				slog.String("request_id", reqID),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Float64("duration_ms", durMs),
				slog.String("remote_ip", ClientIP(r)),
			)
		})
	}
}
