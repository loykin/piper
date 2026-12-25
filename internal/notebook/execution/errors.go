package execution

import (
	"errors"
	"fmt"
)

// ErrNotFound follows the sentinel-error convention internal/notebook uses
// (internal/notebook/errors.go). ErrConflict is an idempotency key reused for
// another request. ErrNoResult: the execution ended before it saved a
// result notebook, or that notebook is gone.
var (
	ErrNotFound = errors.New("execution resource not found")
	ErrNoResult = errors.New("this execution ended without a result")
	ErrConflict = errors.New("idempotency key reused with a different request payload")
)

// Error is a structured domain error carrying one of the stable error codes
// from model.go's ErrCode* constants and whether the caller should retry —
// deliberately HTTP-agnostic (no status code) so this package stays free of
// any transport type, per design doc §4.1's package-boundary rule. The REST
// handler (handler.go's writeExecutionError) maps Code to an HTTP status,
// the same {"error":...,"code":...,"retryable":...} envelope convention
// internal/pipeline/run/handler.go's writeMemberError and
// internal/memberclient/errors.go use elsewhere in this codebase. Message
// must never contain a Jupyter token, endpoint, or raw internal response
// body (design doc §11.3).
type Error struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *Error) Error() string { return e.Message }

func newErr(code string, retryable bool, format string, args ...any) *Error {
	return &Error{Code: code, Retryable: retryable, Message: fmt.Sprintf(format, args...)}
}
