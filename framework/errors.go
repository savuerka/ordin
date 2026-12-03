package framework

import (
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
)

// ErrorCode is a stable, machine-readable public error code.
type ErrorCode string

// Public error codes. The HTTP status is derived from the code.
const (
	CodeBadRequest          ErrorCode = "bad_request"
	CodeUnauthorized        ErrorCode = "unauthorized"
	CodeForbidden           ErrorCode = "forbidden"
	CodeNotFound            ErrorCode = "not_found"
	CodeConflict            ErrorCode = "conflict"
	CodeUnprocessableEntity ErrorCode = "unprocessable_entity"
	CodeInternal            ErrorCode = "internal_error"
	CodeServiceUnavailable  ErrorCode = "service_unavailable"
	CodeTooManyRequests     ErrorCode = "too_many_requests"
	CodeMethodNotAllowed    ErrorCode = "method_not_allowed"
)

var codeStatus = map[ErrorCode]int{
	CodeBadRequest:          http.StatusBadRequest,
	CodeUnauthorized:        http.StatusUnauthorized,
	CodeForbidden:           http.StatusForbidden,
	CodeNotFound:            http.StatusNotFound,
	CodeConflict:            http.StatusConflict,
	CodeUnprocessableEntity: http.StatusUnprocessableEntity,
	CodeInternal:            http.StatusInternalServerError,
	CodeServiceUnavailable:  http.StatusServiceUnavailable,
	CodeTooManyRequests:     http.StatusTooManyRequests,
	CodeMethodNotAllowed:    http.StatusMethodNotAllowed,
}

// HTTPError is the framework error type separating the public part (message,
// code, details — sent to the client) from the internal cause (logged only).
type HTTPError struct {
	Status  int
	Code    ErrorCode
	Message string         // public message
	Err     error          // internal cause, never serialized
	Details map[string]any // optional client-visible details (e.g. "fields")
	stack   []byte         // creation stack for internal errors, log-only
}

// Error implements error. It returns the internal cause when present so logs
// stay informative; the client only ever sees Message.
func (e *HTTPError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s (%s): %v", e.Message, e.Code, e.Err)
	}
	return fmt.Sprintf("%s (%s)", e.Message, e.Code)
}

// Unwrap exposes the internal cause for errors.Is/As.
func (e *HTTPError) Unwrap() error {
	return e.Err
}

// With returns a copy with one client-visible detail attached, e.g.
// err.With("field", "email"). Reserved envelope keys cannot be overridden.
// Returning a copy makes reusable package-level errors safe across requests.
func (e *HTTPError) With(key string, value any) *HTTPError {
	if e == nil {
		return nil
	}
	clone := *e
	clone.Details = make(map[string]any, len(e.Details)+1)
	for existingKey, existingValue := range e.Details {
		clone.Details[existingKey] = existingValue
	}
	switch key {
	case "error", "code", "request_id":
		return &clone
	default:
		clone.Details[key] = value
		return &clone
	}
}

// WithFields attaches a fields map (validation errors).
func (e *HTTPError) WithFields(fields map[string]string) *HTTPError {
	return e.With("fields", fields)
}

// Public creates a client-visible error. The HTTP status is derived from the
// code (bad_request → 400, not_found → 404, ...).
func Public(message string, code ErrorCode) *HTTPError {
	status, ok := codeStatus[code]
	if !ok {
		status = http.StatusBadRequest
	}
	return &HTTPError{Status: status, Code: code, Message: message}
}

// Internal wraps a cause as a 500 internal_error. The client receives only
// the generic "internal server error"; the cause goes to the log.
func Internal(cause error) *HTTPError {
	return &HTTPError{
		Status:  http.StatusInternalServerError,
		Code:    CodeInternal,
		Message: "internal server error",
		Err:     cause,
		stack:   debug.Stack(),
	}
}

// normalizeError converts any handler error into an *HTTPError:
// *HTTPError is used as is, *ValidationError becomes 422 with field details,
// everything else becomes Internal.
func normalizeError(err error) *HTTPError {
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr
	}

	var validationErr *ValidationError
	if errors.As(err, &validationErr) {
		return validationErr.HTTPError()
	}

	return Internal(err)
}

// HTTPError converts a validation failure into a 422 unprocessable_entity
// error with a fields map: {"email": "required", "name": "min=2"}.
func (e *ValidationError) HTTPError() *HTTPError {
	fields := make(map[string]string, len(e.Errors))
	for _, fieldErr := range e.Errors {
		if _, exists := fields[fieldErr.Field]; !exists {
			fields[fieldErr.Field] = fieldErr.Rule
		}
	}
	return Public("validation failed", CodeUnprocessableEntity).WithFields(fields)
}

// errorPayload builds the response envelope:
// {"error": "...", "code": "...", "request_id": "...", ...details}
func errorPayload(httpErr *HTTPError, requestID string) map[string]any {
	payload := make(map[string]any, len(httpErr.Details)+3)
	for key, value := range httpErr.Details {
		payload[key] = value
	}
	// System fields are assigned last so even a manually-constructed HTTPError
	// cannot override the stable envelope contract through Details.
	payload["error"] = httpErr.Message
	payload["code"] = string(httpErr.Code)
	if requestID != "" {
		payload["request_id"] = requestID
	} else {
		delete(payload, "request_id")
	}
	return payload
}
