package common

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Connecting to a browser both reaches it and then sets things up locally. Only
// the first kind of failure is the browser being unavailable, and a caller that
// cannot tell them apart ends up blaming an unreachable browser for a directory
// it could not create.
func TestIsUnreachable(t *testing.T) {
	t.Parallel()

	cause := errors.New("dial tcp 127.0.0.1:1: connect: connection refused")

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "marked",
			err:  AsUnreachable(cause),
			want: true,
		},
		{
			name: "marked and then wrapped",
			err:  fmt.Errorf("connecting to browser DevTools URL: %w", AsUnreachable(cause)),
			want: true,
		},
		{
			name: "marked, wrapped twice",
			err: fmt.Errorf("connecting to browser: %w",
				fmt.Errorf("connecting to browser DevTools URL: %w", AsUnreachable(cause))),
			want: true,
		},
		{
			name: "a local failure during setup is not unreachable",
			err:  fmt.Errorf("browser connect: %w", errors.New("mkdir /nope: permission denied")),
			want: false,
		},
		{
			name: "unmarked",
			err:  cause,
			want: false,
		},
		{
			name: "nil",
			err:  nil,
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, IsUnreachable(tt.err))
		})
	}
}

// The mark must not show up in what a user reads, so that attaching it cannot
// change an error message.
func TestAsUnreachableKeepsTheMessage(t *testing.T) {
	t.Parallel()

	cause := errors.New("i/o timeout")
	marked := AsUnreachable(cause)

	require.Error(t, marked)
	assert.Equal(t, cause.Error(), marked.Error())
	assert.ErrorIs(t, marked, cause, "the cause must stay reachable through the mark")

	assert.Equal(t,
		"connecting to browser DevTools URL: i/o timeout",
		fmt.Errorf("connecting to browser DevTools URL: %w", marked).Error(),
	)
}

// Marking nothing must stay nothing, so callers can mark unconditionally.
func TestAsUnreachableNil(t *testing.T) {
	t.Parallel()

	assert.NoError(t, AsUnreachable(nil)) //nolint:testifylint // asserting the nil itself
}
