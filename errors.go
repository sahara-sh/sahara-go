package sahara

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

var (
	// ErrNotSent is in the error of a call that was not sent, so it changed nothing.
	ErrNotSent = errors.New("not sent")
	// ErrNoAnswer is in the error of a call that got no clear answer, or an
	// earlier try of it did not, so it can have taken effect.
	ErrNoAnswer = errors.New("no clear answer")
	// ErrUnreadable is in the error of a call that the install did, with an answer that cannot be read.
	ErrUnreadable = errors.New("the answer cannot be read")
)

// RunCanceledError is a run whose context ended after its command was sent.
type RunCanceledError struct {
	// The sandbox.
	SandboxID string
	// The command, which goes on if it started.
	CommandID string
	// How the context ended.
	Err error
}

// Error says which command goes on.
func (e *RunCanceledError) Error() string {
	return "the run was canceled, and command " + e.CommandID + " goes on in sandbox " + e.SandboxID + " if it started: " + e.Err.Error()
}

// Unwrap gives how the context ended.
func (e *RunCanceledError) Unwrap() error { return e.Err }

// Error says what the install answered.
func (a *APIError) Error() string {
	return fmt.Sprintf("%s (%s): %s", a.Kind, a.Reason, a.Message)
}

func (c *Client) refusalIn(response *http.Response) error {
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return &lostError{cause: fmt.Errorf("status %d: %w", response.StatusCode, err), sent: true}
	}
	refusal := new(APIError)
	if json.Unmarshal(data, refusal) != nil || refusal.Kind == "" {
		return &lostError{cause: fmt.Errorf("status %d with an answer that is not the install's", response.StatusCode), sent: true}
	}
	refusal.Message = strings.ReplaceAll(refusal.Message, string(c.token), fmt.Sprint(c.token))
	return refusal
}

func mayHaveHappened(failure error) bool {
	if lost, ok := errors.AsType[*lostError](failure); ok {
		return lost.sent
	}
	if errors.Is(failure, ErrNoAnswer) || errors.Is(failure, ErrUnreadable) {
		return true
	}
	refusal, ok := errors.AsType[*APIError](failure)
	return ok && !saysNothingWasDone(refusal.Kind)
}

func saysNothingWasDone(kind ErrorKind) bool {
	switch kind {
	case ErrorKindOverloaded, ErrorKindInvalidRequest, ErrorKindUnauthenticated, ErrorKindNotFound,
		ErrorKindConflict, ErrorKindRejected, ErrorKindNotReady:
		return true
	}
	return false
}

type lostError struct {
	cause error
	sent  bool
}

func (e *lostError) Error() string { return e.cause.Error() }

func (e *lostError) Unwrap() error { return e.cause }

func (e *lostError) forGood() bool {
	_, untrusted := errors.AsType[*untrustedError](e.cause)
	return untrusted
}

func (e *lostError) public() error {
	if errors.Is(e.cause, context.DeadlineExceeded) || errors.Is(e.cause, context.Canceled) {
		return errors.New(e.cause.Error())
	}
	return e.cause
}

// SandboxErrorKind is what a sandbox did not do.
type SandboxErrorKind string

// The values of SandboxErrorKind.
const (
	// SandboxErrorKindNotReady: the sandbox did not become ready.
	SandboxErrorKindNotReady SandboxErrorKind = "not_ready"
	// SandboxErrorKindCommandLost: the sandbox booted again while the command ran.
	SandboxErrorKindCommandLost SandboxErrorKind = "command_lost"
	// SandboxErrorKindCommandNotStarted: the command did not start.
	SandboxErrorKindCommandNotStarted SandboxErrorKind = "command_not_started"
	// SandboxErrorKindSnapshotFailed: the snapshot of the sandbox failed.
	SandboxErrorKindSnapshotFailed SandboxErrorKind = "snapshot_failed"
)

// SandboxError is a sandbox that did not do what was asked of it.
type SandboxError struct {
	// What it did not do.
	Kind SandboxErrorKind
	// The sandbox.
	SandboxID string
	// What happened, for a person.
	Message string
	// Why the install says the sandbox is as it is.
	Diagnosis Diagnosis
	// What ended the wait, if the install did not.
	Err error
}

// Error says what happened to which sandbox.
func (e *SandboxError) Error() string {
	text := "sandbox " + e.SandboxID + " " + e.Message
	if e.Err != nil {
		text += ": " + e.Err.Error()
	}
	return text
}

// Unwrap gives what ended the wait.
func (e *SandboxError) Unwrap() error { return e.Err }
