package errext

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.k6.io/k6/v2/errext/exitcodes"
)

// An InterruptError built the way test.abort() builds it must keep reporting a
// script abort and exit 108: everything that existed before AbortedBy depends
// on the zero value meaning exactly that.
func TestInterruptErrorDefaultsToScriptAbort(t *testing.T) {
	t.Parallel()

	err := &InterruptError{Reason: AbortTest}

	assert.Equal(t, AbortedByScriptAbort, err.AbortReason())
	assert.Equal(t, exitcodes.ScriptAborted, err.ExitCode())
}

// A dependency failure must be distinguishable from the script aborting itself,
// both by the reason and by the exit code: a caller watching only the process
// sees nothing but the latter.
func TestInterruptErrorDependency(t *testing.T) {
	t.Parallel()

	err := &InterruptError{
		Reason:    "the browser could not be reached",
		AbortedBy: AbortedByDependency,
	}

	assert.Equal(t, AbortedByDependency, err.AbortReason())
	assert.Equal(t, exitcodes.DependencyUnavailable, err.ExitCode())
	assert.NotEqual(t, exitcodes.ScriptAborted, err.ExitCode(),
		"a dependency failure reported as a script abort is the bug this exists to fix")
	assert.Equal(t, "the browser could not be reached", err.Error())

	// It still halts the run: handleInterrupt keys on this and nothing else.
	assert.True(t, IsInterruptError(err))
}

// The exit code follows from the reason, so the two cannot be set to disagree.
func TestInterruptErrorExitCodeFollowsReason(t *testing.T) {
	t.Parallel()

	for reason, want := range map[AbortReason]exitcodes.ExitCode{
		AbortedByScriptAbort: exitcodes.ScriptAborted,
		AbortedByDependency:  exitcodes.DependencyUnavailable,
		AbortedByUser:        exitcodes.ScriptAborted,
	} {
		err := &InterruptError{Reason: "x", AbortedBy: reason}
		assert.Equalf(t, want, err.ExitCode(), "abort reason %d", reason)
	}
}
