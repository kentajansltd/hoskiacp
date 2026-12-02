// Package proto is the wire format between hoskia-web / hoskia CLI and the
// root agent: one JSON request and one JSON response per Unix socket
// connection, each terminated by a newline.
package proto

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Request asks the agent to run one operation.
type Request struct {
	Op string `json:"op"`
	// Actor is the panel user on whose behalf the call is made. hoskia-web
	// sets it from the authenticated session. The agent re-checks that the
	// actor is allowed to run Op on the target.
	Actor string `json:"actor,omitempty"`
	// Impersonator is the real admin when an admin acts as another user
	// (recorded in the audit log; the UI for this comes in Phase 5).
	Impersonator string          `json:"impersonator,omitempty"`
	IP           string          `json:"ip,omitempty"`
	Args         json.RawMessage `json:"args,omitempty"`
}

// Response is the agent's answer.
type Response struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
	JobID  int64           `json:"job_id,omitempty"`
}

// Error codes.
const (
	CodeInvalid    = "invalid"
	CodeForbidden  = "forbidden"
	CodeNotFound   = "not_found"
	CodeConflict   = "conflict"
	CodeAuthFailed = "auth_failed"
	CodeJobFailed  = "job_failed"
	CodeInternal   = "internal"
)

// Error is a typed error that crosses the socket.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

func Errf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsError converts any error to a *Error (internal if untyped).
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: CodeInternal, Message: err.Error()}
}

// MaxMessage bounds a single request or response line.
const MaxMessage = 1 << 20
