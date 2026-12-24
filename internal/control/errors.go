package control

import (
	"errors"
	"net/http"
)

// ErrorCode is a stable, transport-independent application error identifier.
type ErrorCode string

const (
	CodeInvalidRequest      ErrorCode = "invalid_request"
	CodeUnauthenticated     ErrorCode = "unauthenticated"
	CodePermissionDenied    ErrorCode = "permission_denied"
	CodeNotFound            ErrorCode = "not_found"
	CodeRevisionConflict    ErrorCode = "revision_conflict"
	CodeIdempotencyConflict ErrorCode = "idempotency_conflict"
	CodeValidationFailed    ErrorCode = "validation_failed"
	CodeRateLimited         ErrorCode = "rate_limited"
	CodeServiceUnavailable  ErrorCode = "service_unavailable"
)

// Error represents a sanitized, structured control-plane failure.
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Cause   error     `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return string(e.Code)
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// HTTPStatus maps the error code to its canonical HTTP status code.
func (e *Error) HTTPStatus() int {
	if e == nil {
		return http.StatusOK
	}
	switch e.Code {
	case CodeInvalidRequest:
		return http.StatusBadRequest
	case CodeUnauthenticated:
		return http.StatusUnauthorized
	case CodePermissionDenied:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeRevisionConflict, CodeIdempotencyConflict:
		return http.StatusConflict
	case CodeValidationFailed:
		return http.StatusUnprocessableEntity
	case CodeRateLimited:
		return http.StatusTooManyRequests
	case CodeServiceUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// NewError creates a sanitized control error.
func NewError(code ErrorCode, message string, cause error) *Error {
	return &Error{Code: code, Message: message, Cause: cause}
}

// AsError extracts a *Error from err, wrapping unknown errors as service_unavailable.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var ce *Error
	if errors.As(err, &ce) {
		return ce
	}
	return NewError(CodeServiceUnavailable, "operation failed", err)
}
