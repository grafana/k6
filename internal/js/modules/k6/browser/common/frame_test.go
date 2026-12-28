package common

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/k6ext/k6test"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/log"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/runtime"
	"github.com/stretchr/testify/require"
)

// Test calling Frame.document does not panic with a nil document.
// See: Issue #53 for details.
func TestFrameNilDocument(t *testing.T) {
	t.Parallel()

	vu := k6test.NewVU(t)
	log := log.NewNullLogger()

	fm := NewFrameManager(vu.Context(), nil, nil, nil, log)
	frame := NewFrame(vu.Context(), fm, nil, cdp.FrameID("42"), log)

	// frame should not panic with a nil document
	stub := &executionContextTestStub{
		evalFn: func(apiCtx context.Context, opts evalOptions, js string, args ...any) (res any, err error) {
			// return nil to test for panic
			return nil, nil //nolint:nilnil
		},
	}

	// document() waits for the main execution context
	ok := make(chan struct{}, 1)
	go func() {
		frame.setContext(mainWorld, stub)
		ok <- struct{}{}
	}()
	select {
	case <-ok:
	case <-time.After(time.Second):
		require.FailNow(t, "cannot set the main execution context, frame.setContext timed out")
	}

	require.NotPanics(t, func() {
		_, err := frame.document()
		require.Error(t, err)
	})

	// frame gets the document from the evaluate call
	want := &ElementHandle{}
	stub.evalFn = func(
		apiCtx context.Context, opts evalOptions, js string, args ...any,
	) (res any, err error) {
		return want, nil
	}
	got, err := frame.document()
	require.NoError(t, err)
	require.Equal(t, want, got)

	// frame sets documentHandle in the document method
	got = frame.documentHandle
	require.Equal(t, want, got)
}

// See: Issue #177 for details.
func TestFrameManagerFrameAbortedNavigationShouldEmitANonNilPendingDocument(t *testing.T) {
	t.Parallel()

	ctx, log := context.Background(), log.NewNullLogger()

	// add the frame to frame manager
	fm := NewFrameManager(ctx, nil, nil, NewTimeoutSettings(nil), log)
	frame := NewFrame(ctx, fm, nil, cdp.FrameID("42"), log)
	fm.frames[frame.id] = frame

	// listen for frame navigation events
	recv := make(chan Event)
	frame.on(ctx, []string{EventFrameNavigation}, recv)

	// emit the navigation event
	frame.pendingDocument = &DocumentInfo{
		documentID: "42",
	}
	fm.frameAbortedNavigation(frame.id, "any error", frame.pendingDocument.documentID)

	// receive the emitted event and verify that emitted document
	// is not nil.
	e := <-recv
	require.IsType(t, &NavigationEvent{}, e.data, "event should be a navigation event")
	ne := e.data.(*NavigationEvent)
	require.NotNil(t, ne, "event should not be nil")
	require.NotNil(t, ne.newDocument, "emitted document should not be nil")

	// since the navigation is aborted, the aborting frame should have
	// a nil pending document.
	require.Nil(t, frame.pendingDocument)
}

type executionContextTestStub struct {
	ExecutionContext
	evalFn func(
		apiCtx context.Context, opts evalOptions, js string, args ...any,
	) (res any, err error)
}

func (e *executionContextTestStub) eval( // this needs to be a pointer as otherwise it will copy the mutex inside of it
	apiCtx context.Context, opts evalOptions, js string, args ...any,
) (res any, err error) {
	return e.evalFn(apiCtx, opts, js, args...)
}

func TestBuildAttributeSelector(t *testing.T) {
	t.Parallel()

	f := &Frame{}

	tests := []struct {
		name      string
		attrName  string
		attrValue string
		opts      *GetByBaseOptions
		want      string
	}{
		{
			name:      "empty",
			attrName:  "",
			attrValue: "",
			opts:      nil,
			want:      "internal:attr=[=]",
		},
		{
			name:      "unquoted_no_opts",
			attrName:  "data-test",
			attrValue: "foo",
			opts:      nil,
			want:      "internal:attr=[data-test=foo]",
		},
		{
			name:      "quoted_single_nil_opts",
			attrName:  "data-test",
			attrValue: "'Foo Bar'",
			opts:      nil,
			want:      "internal:attr=[data-test='Foo Bar'i]",
		},
		{
			name:      "quoted_single_exact_false",
			attrName:  "data-test",
			attrValue: "'Foo Bar'",
			opts:      &GetByBaseOptions{Exact: new(false)},
			want:      "internal:attr=[data-test='Foo Bar'i]",
		},
		{
			name:      "quoted_single_exact_true",
			attrName:  "data-test",
			attrValue: "'Foo Bar'",
			opts:      &GetByBaseOptions{Exact: new(true)},
			want:      "internal:attr=[data-test='Foo Bar's]",
		},
		{
			name:      "quoted_double_exact_true",
			attrName:  "data-test",
			attrValue: "\"Foo Bar\"",
			opts:      &GetByBaseOptions{Exact: new(true)},
			want:      "internal:attr=[data-test=\"Foo Bar\"s]",
		},
		{
			name:      "quoted_double_exact_false",
			attrName:  "data-test",
			attrValue: "\"Foo Bar\"",
			opts:      &GetByBaseOptions{Exact: new(false)},
			want:      "internal:attr=[data-test=\"Foo Bar\"i]",
		},
		{
			name:      "quoted_single_exact_nil",
			attrName:  "data-test",
			attrValue: "'Foo Bar'",
			opts:      &GetByBaseOptions{Exact: nil},
			want:      "internal:attr=[data-test='Foo Bar'i]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := f.buildAttributeSelector(tc.attrName, tc.attrValue, tc.opts)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestIsQuotedText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "empty", in: "", want: false},
		{name: "unquoted", in: "foo", want: false},
		{name: "single_quoted", in: "'foo'", want: true},
		{name: "double_quoted", in: "\"foo\"", want: true},
		{name: "mismatched_quotes_1", in: "'foo\"", want: false},
		{name: "mismatched_quotes_2", in: "\"foo'", want: false},
		{name: "just_single_quote", in: "'", want: false},
		{name: "just_double_quote", in: "\"", want: false},
		{name: "two_single_quotes", in: "''", want: true},
		{name: "two_double_quotes", in: "\"\"", want: true},
		{name: "leading_space_then_quoted", in: " 'foo'", want: true},
		{name: "trailing_space_after_quoted", in: "'foo' ", want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := isQuotedText(tc.in)
			if got != tc.want {
				t.Fatalf("isQuotedText(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// A JavaScript execution context can disappear while a document is being
// obtained. The locator must continue to the new document, even if there
// are more than 20 context replacements.
func TestLocatorWaitForContextReplacements(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	logger := log.NewNullLogger()
	fm := NewFrameManager(ctx, nil, nil, nil, logger)
	frame := NewFrame(ctx, fm, nil, "42", logger)
	terminalErr := errors.New("invalid selector")
	const replacements = 25
	contexts := make([]*executionContextTestStub, replacements+1)
	for i := range contexts {
		contexts[i] = &executionContextTestStub{}
	}
	for i := range contexts[:replacements] {
		contexts[i].evalFn = func(context.Context, evalOptions, string, ...any) (any, error) {
			go frame.setContext(mainWorld, contexts[i+1])
			return nil, errors.New("Execution context was destroyed")
		}
	}
	contexts[replacements].evalFn = func(context.Context, evalOptions, string, ...any) (any, error) {
		return nil, terminalErr
	}
	frame.setContext(mainWorld, contexts[0])

	locator := NewLocator(ctx, nil, "#ready", frame, logger)
	err := locator.WaitFor(NewFrameWaitForSelectorOptions(4 * time.Second))
	require.ErrorIs(t, err, terminalErr)
}

func TestLocatorWaitForContextTermination(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(context.CancelFunc, *Frame)
		want  error
	}{
		{"timeout", func(context.CancelFunc, *Frame) {}, context.DeadlineExceeded},
		{"cancel", func(cancel context.CancelFunc, _ *Frame) { cancel() }, context.Canceled},
		{"detached", func(_ context.CancelFunc, f *Frame) { f.setDetached(true) }, ErrFrameDetached},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			logger := log.NewNullLogger()
			fm := NewFrameManager(ctx, nil, nil, nil, logger)
			frame := NewFrame(ctx, fm, nil, "42", logger)
			tc.setup(cancel, frame)
			locator := NewLocator(ctx, nil, "#ready", frame, logger)
			require.ErrorIs(t, locator.WaitFor(NewFrameWaitForSelectorOptions(50*time.Millisecond)), tc.want)
		})
	}
}

func TestLocatorWaitForDoesNotRetrySameContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logger := log.NewNullLogger()
	fm := NewFrameManager(ctx, nil, nil, nil, logger)
	frame := NewFrame(ctx, fm, nil, "42", logger)
	calls := 0
	frame.setContext(mainWorld, &executionContextTestStub{
		evalFn: func(context.Context, evalOptions, string, ...any) (any, error) {
			calls++
			return nil, errors.New("Cannot find context with specified id")
		},
	})
	locator := NewLocator(ctx, nil, "#ready", frame, logger)
	require.ErrorIs(t, locator.WaitFor(NewFrameWaitForSelectorOptions(50*time.Millisecond)), context.DeadlineExceeded)
	require.Equal(t, 1, calls)
}

// selectorNavigationSession simulates successful document/script evaluation,
// followed by an execution-context replacement while the selector is waiting.
type selectorNavigationSession struct {
	session
	frame     *Frame
	ctx       context.Context
	logger    *log.Logger
	current   runtime.ExecutionContextID
	remaining int
	waits     int
	deadline  time.Time
}

func (s *selectorNavigationSession) Execute(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		return errors.New("selector command is missing its timeout")
	}
	if s.deadline.IsZero() {
		s.deadline = deadline
	}
	if !s.deadline.Equal(deadline) {
		return errors.New("selector timeout changed during navigation")
	}
	remote := result.(*runtime.EvaluateResult)
	switch method {
	case runtime.CommandEvaluate:
		p := params.(*runtime.EvaluateParams)
		if p.ContextID != s.current {
			return fmt.Errorf("evaluating stale context %d", p.ContextID)
		}
		remote.Result = &runtime.RemoteObject{Type: runtime.RemoteObjectTypeObject, ObjectID: "script"}
		if p.Expression == "document\n//# sourceURL="+evaluationScriptURL {
			remote.Result.Subtype = runtime.RemoteObjectSubtypeNode
			remote.Result.ObjectID = "document"
		}
	case runtime.CommandCallFunctionOn:
		p := params.(*runtime.CallFunctionOnParams)
		if p.ExecutionContextID != s.current {
			return fmt.Errorf("waiting in stale context %d", p.ExecutionContextID)
		}
		s.waits++
		if s.remaining > 0 {
			s.remaining--
			s.current++
			s.frame.setContext(mainWorld, NewExecutionContext(s.ctx, s, s.frame, s.current, s.logger))
			return &cdproto.Error{Code: devToolsServerErrorCode, Message: "Execution context was destroyed"}
		}
		remote.Result = &runtime.RemoteObject{
			Type: runtime.RemoteObjectTypeObject, Subtype: runtime.RemoteObjectSubtypeNode, ObjectID: "ready",
		}
	default:
		return fmt.Errorf("unexpected CDP method %s", method)
	}
	return nil
}

func TestLocatorWaitForAcrossCDPContextReplacements(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logger := log.NewNullLogger()
	fm := NewFrameManager(ctx, nil, nil, nil, logger)
	frame := NewFrame(ctx, fm, nil, "42", logger)
	const replacements = 25
	sess := &selectorNavigationSession{
		session: &Session{id: "session"}, frame: frame, ctx: ctx,
		logger: logger, current: 1, remaining: replacements,
	}
	frame.setContext(mainWorld, NewExecutionContext(ctx, sess, frame, sess.current, logger))

	opts := NewFrameWaitForSelectorOptions(2 * time.Second)
	locator := NewLocator(ctx, nil, "#ready", frame, logger)
	require.NoError(t, locator.WaitFor(opts))
	require.Equal(t, replacements+1, sess.waits)
	require.Equal(t, 2*time.Second, opts.Timeout)
	require.False(t, opts.Strict, "the locator must not mutate caller options")
}
