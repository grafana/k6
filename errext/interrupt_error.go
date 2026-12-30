package errext

import (
	"errors"

	"go.k6.io/k6/v2/errext/exitcodes"
)

// InterruptError is an error that halts engine execution
type InterruptError struct {
	Reason string

	// AbortedBy says why the run was halted. The zero value means
	// AbortedByScriptAbort, so an InterruptError built without it keeps
	// behaving as the one test.abort() raises.
	//
	// It exists so that a module halting the run for its own reasons is not
	// reported as the script having aborted itself: an unreachable dependency
	// and a deliberate test.abort() are different events, and telling a user
	// their script called test.abort() when it did not sends them looking for
	// code that does not exist.
	AbortedBy AbortReason
}

// NewDependencyInterrupt returns an InterruptError that halts the run because
// something k6 depends on was unavailable. Use it where the failure is outside
// the script's control and outside k6's: see AbortedByDependency.
func NewDependencyInterrupt(reason string) *InterruptError {
	return &InterruptError{Reason: reason, AbortedBy: AbortedByDependency}
}

var _ interface {
	HasExitCode
	HasAbortReason
} = &InterruptError{}

// Error returns the reason of the interruption.
func (i *InterruptError) Error() string {
	return i.Reason
}

// ExitCode returns the status code used when the k6 process exits. It follows
// from AbortReason, so that the exit code and the reason cannot disagree.
func (i *InterruptError) ExitCode() exitcodes.ExitCode {
	if i.AbortReason() == AbortedByDependency {
		return exitcodes.DependencyUnavailable
	}

	return exitcodes.ScriptAborted
}

// AbortReason is used to signal why an InterruptError halted the run. It
// defaults to the test.abort() function in k6/execution, which is what raises
// an InterruptError with no reason set.
func (i *InterruptError) AbortReason() AbortReason {
	if i.AbortedBy == 0 {
		return AbortedByScriptAbort
	}

	return i.AbortedBy
}

// AbortTest is the reason emitted when a test script calls test.abort()
const AbortTest = "test aborted"

// MarkedAsFailedTest is the reason emitted when a test script fails
const MarkedAsFailedTest = "test marked as failed"

// IsInterruptError returns true if err is *InterruptError.
func IsInterruptError(err error) bool {
	if err == nil {
		return false
	}
	var intErr *InterruptError
	return errors.As(err, &intErr)
}
