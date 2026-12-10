// Package apperr defines the error type that business logic returns.
//
// Services describe *what* went wrong (Kind + machine-readable Code) without
// knowing about HTTP. The HTTP layer maps Kind to a status code in one place.
package apperr

import (
	"errors"
	"fmt"
)

// Kind classifies an error for the transport layer.
type Kind int

const (
	KindInvalid       Kind = iota + 1 // malformed or invalid input -> 400
	KindUnauthorized                  // missing/invalid credentials -> 401
	KindNotFound                      // resource does not exist (for this merchant) -> 404
	KindConflict                      // valid request that conflicts with current state -> 409
	KindUnprocessable                 // semantically unacceptable request -> 422
)

// Error is a business error safe to show to API clients.
type Error struct {
	Kind    Kind
	Code    string            // stable, machine-readable, e.g. INSUFFICIENT_INVENTORY
	Message string            // human-readable
	Details map[string]string // optional, e.g. per-field validation errors
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

// New creates an *Error.
func New(kind Kind, code, message string) *Error {
	return &Error{Kind: kind, Code: code, Message: message}
}

// WithDetails returns a copy of e with details attached.
func (e *Error) WithDetails(details map[string]string) *Error {
	cp := *e
	cp.Details = details
	return &cp
}

// As extracts an *Error from err's chain.
func As(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// Validation collects field errors and turns them into one KindInvalid error.
type Validation map[string]string

// Add records a problem with a field. The first problem per field wins.
func (v Validation) Add(field, problem string) {
	if _, exists := v[field]; !exists {
		v[field] = problem
	}
}

// Err returns nil when there are no problems.
func (v Validation) Err() error {
	if len(v) == 0 {
		return nil
	}
	return New(KindInvalid, "VALIDATION_FAILED", "Request validation failed.").WithDetails(v)
}
