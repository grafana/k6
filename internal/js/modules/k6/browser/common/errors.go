package common

import (
	"errors"
	"fmt"

	"github.com/chromedp/cdproto/runtime"
)

// Error is a common package error.
type Error string

// Error satisfies the builtin error interface.
func (e Error) Error() string {
	return string(e)
}

// Error types.
const (
	ErrUnexpectedRemoteObjectWithID Error = "cannot extract value when remote object ID is given"
	ErrChannelClosed                Error = "channel closed"
	ErrFrameDetached                Error = "frame detached"
	ErrJSHandleDisposed             Error = "JS handle is disposed"
	ErrJSHandleInvalid              Error = "JS handle is invalid"
	ErrTargetCrashed                Error = "Target has crashed"
	ErrTimedOut                     Error = "timed out"
	ErrWrongExecutionContext        Error = "JS handles can be evaluated only in the context they were created"
)

type BigIntParseError struct {
	err error
}

// Error satisfies the builtin error interface.
func (e BigIntParseError) Error() string {
	return fmt.Sprintf("parsing bigint: %v", e.err)
}

// Is satisfies the builtin error Is interface.
func (e BigIntParseError) Is(target error) bool {
	_, ok := target.(BigIntParseError)
	return ok
}

// Unwrap satisfies the builtin error Unwrap interface.
func (e BigIntParseError) Unwrap() error {
	return e.err
}

// unreachableError marks a failure to reach the browser over its DevTools
// endpoint: the socket was refused, or the browser accepted it and then did not
// answer. It prints exactly as the error it wraps.
//
// It exists so that a caller can tell that apart from a failure to set up a
// browser that answered perfectly well, since the two are nobody's fault in the
// same way. Only the former is a dependency being unavailable.
type unreachableError struct {
	err error
}

// Error satisfies the builtin error interface.
func (e unreachableError) Error() string {
	return e.err.Error()
}

// Unwrap satisfies the builtin error Unwrap interface.
func (e unreachableError) Unwrap() error {
	return e.err
}

// AsUnreachable marks err as a failure to reach the browser. Use it only where
// the browser itself did not answer. A local failure that merely happens during
// connection setup, such as creating a directory, is not one.
func AsUnreachable(err error) error {
	if err == nil {
		return nil
	}

	return unreachableError{err}
}

// IsUnreachable reports whether err, or anything it wraps, was marked by
// AsUnreachable.
func IsUnreachable(err error) bool {
	var target unreachableError
	return errors.As(err, &target)
}

type UnserializableValueError struct {
	UnserializableValue runtime.UnserializableValue
}

// Error satisfies the builtin error interface.
func (e UnserializableValueError) Error() string {
	return fmt.Sprintf("unsupported unserializable value: %s", e.UnserializableValue)
}
