// Package httpx holds small Gin-request helpers shared across domain
// handlers, so that every endpoint reads and answers the same way.
package httpx

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

// InternalError answers 500 for an unexpected failure. The full error goes to
// the server log with a short reference id; the response carries only
// `message` (default "internal error") and that reference, e.g.
// {"error":"internal error (ref 3f9a2c1b)"}. Raw errors — SQL, file paths,
// upstream response bodies — stay out of the API, and an operator still gets
// the whole cause by searching the log for the ref the user reports.
func InternalError(c *gin.Context, err error, message ...string) {
	msg := "internal error"
	if len(message) > 0 && message[0] != "" {
		msg = message[0]
	}
	ref := newRef()
	attrs := []any{"ref", ref, "route", c.FullPath(), "err", err}
	if c.Request != nil {
		attrs = append(attrs, "method", c.Request.Method, "path", c.Request.URL.Path)
	}
	slog.Error(msg, attrs...)
	AbortError(c, http.StatusInternalServerError, msg+" (ref "+ref+")")
}

// ErrorResponse is the body of every error answer, 4xx and 5xx (OpenAPI
// schema Error). Code names a failure a client acts on (for example
// "volume_unavailable"); Retryable says the same request may succeed
// later. Handlers write it through Error, AbortError or, with a code,
// c.JSON(status, ErrorResponse{...}); never as a map.
type ErrorResponse struct {
	Error     string `json:"error"`
	Code      string `json:"code,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
}

// Error answers status with message as the error body.
func Error(c *gin.Context, status int, message string) {
	c.JSON(status, ErrorResponse{Error: message})
}

// AbortError answers status with message and stops the handler chain.
func AbortError(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, ErrorResponse{Error: message})
}

func newRef() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
