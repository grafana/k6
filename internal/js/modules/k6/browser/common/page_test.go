package common

import (
	"context"
	"errors"
	"testing"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/log"
	"go.k6.io/k6/v2/metrics"
)

// TestPageLocator can be removed later on when we add integration
// tests. Since we don't yet have any of them, it makes sense to keep
// this test.
func TestPageLocator(t *testing.T) {
	t.Parallel()

	const (
		wantMainFrameID = "1"
		wantSelector    = "span"
	)
	ctx := context.TODO()
	p := &Page{
		ctx: ctx,
		frameManager: &FrameManager{
			ctx:       ctx,
			mainFrame: &Frame{id: wantMainFrameID, ctx: ctx},
		},
	}
	l := p.Locator(wantSelector, nil)
	assert.Equal(t, wantSelector, l.selector)
	assert.Equal(t, wantMainFrameID, string(l.frame.id))

	// other behavior will be tested via integration tests
}

// pageCloseSessionStub replies to commands with the errors in errs, keyed by the command method.
// It never emits any events, including target.EventDetachedFromTarget.
type pageCloseSessionStub struct {
	session
	errs map[string]error
}

func (s *pageCloseSessionStub) ID() target.SessionID { return "session" }

func (s *pageCloseSessionStub) Execute(_ context.Context, method string, _, _ any) error {
	return s.errs[method]
}

// The browser emits target.EventDetachedFromTarget independently of Page.Close, so the page
// should be marked as closed without it.
func TestPageCloseMarksPageAsClosed(t *testing.T) {
	t.Parallel()

	errFailed := errors.New("failed")

	tests := map[string]struct {
		errs       map[string]error
		wantErr    error
		wantClosed bool
	}{
		"closed": {
			wantClosed: true,
		},
		// The session can be closed before the reply to the close command arrives.
		"session_closed_while_closing": {
			errs:       map[string]error{target.CommandCloseTarget: context.Canceled},
			wantClosed: true,
		},
		"remove_binding_failed": {
			errs:       map[string]error{runtime.CommandRemoveBinding: errFailed},
			wantErr:    errFailed,
			wantClosed: true,
		},
		"close_target_failed": {
			errs:       map[string]error{target.CommandCloseTarget: errFailed},
			wantErr:    errFailed,
			wantClosed: false,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			logger := log.NewNullLogger()
			ts := NewTimeoutSettings(nil)
			fm := NewFrameManager(ctx, nil, nil, ts, logger)
			fm.mainFrame = NewFrame(ctx, fm, nil, "frame", logger)
			fm.mainFrame.setContext(mainWorld, &executionContextTestStub{
				evalFn: func(context.Context, evalOptions, string, ...any) (any, error) {
					return nil, nil //nolint:nilnil
				},
			})
			p := &Page{
				ctx:             ctx,
				cancelCtx:       cancel,
				teardownCtx:     t.Context(),
				session:         &pageCloseSessionStub{errs: tt.errs},
				frameManager:    fm,
				timeoutSettings: ts,
				closing:         make(chan struct{}),
				logger:          logger,
			}
			require.False(t, p.IsClosed())

			require.ErrorIs(t, p.Close(), tt.wantErr)
			assert.Equal(t, tt.wantClosed, p.IsClosed())
		})
	}
}

func TestPageEventHandlersLifecycle(t *testing.T) {
	t.Parallel()

	p := &Page{
		eventHandlers: make(map[PageEventName][]pageEventHandlerRecord),
	}

	// Add some handlers to the page event handling system.
	handler := func(PageEvent) error { return nil }
	id1, err := p.addEventHandler(PageEventRequest, handler)
	assert.NoError(t, err)
	id2, err := p.addEventHandler(PageEventRequest, handler)
	assert.NoError(t, err)
	id3, err := p.addEventHandler(PageEventResponse, handler)
	assert.NoError(t, err)

	// Check if the handlers are registered correctly.
	assert.True(t, p.hasEventHandler(PageEventRequest))
	assert.True(t, p.hasEventHandler(PageEventResponse))
	assert.False(t, p.hasEventHandler(PageEventConsole))

	// Remove the handlers and check if they are removed correctly.
	p.removeEventHandler(PageEventRequest, id1)
	p.removeEventHandler(PageEventRequest, id2)
	assert.False(t, p.hasEventHandler(PageEventRequest))
	p.removeEventHandler(PageEventResponse, id3)
	assert.False(t, p.hasEventHandler(PageEventResponse))
}

func TestPageEventHandlerIterator(t *testing.T) {
	t.Parallel()

	newPage := func() *Page {
		return &Page{
			eventHandlers: make(map[PageEventName][]pageEventHandlerRecord),
		}
	}

	t.Run("zero", func(t *testing.T) {
		t.Parallel()

		n := 0
		for range newPage().eventHandlersByName(PageEventConsole) {
			n++
		}
		assert.Zero(t, n, "must not yield any handlers")
	})

	t.Run("single_handler", func(t *testing.T) {
		t.Parallel()

		var called bool

		page := newPage()
		_, err := page.addEventHandler(PageEventConsole, func(event PageEvent) error {
			called = true
			return nil
		})
		require.NoError(t, err)
		for handle := range page.eventHandlersByName(PageEventConsole) {
			_ = handle(PageEvent{})
		}
		assert.Truef(t, called, "did not call the registered handler")
	})

	t.Run("multiple_handlers", func(t *testing.T) {
		t.Parallel()

		var called []int

		p := newPage()
		_, err := p.addEventHandler(PageEventResponse, func(event PageEvent) error {
			called = append(called, 1)
			return nil
		})
		require.NoError(t, err)
		_, err = p.addEventHandler(PageEventResponse, func(event PageEvent) error {
			called = append(called, 2)
			return nil
		})
		require.NoError(t, err)

		for handle := range p.eventHandlersByName(PageEventResponse) {
			_ = handle(PageEvent{})
		}
		assert.Lenf(t, called, 2, "must call all registered handlers")
		assert.Equal(t, []int{1, 2}, called, "must call handlers in order of registration")
	})

	t.Run("handler_error", func(t *testing.T) {
		t.Parallel()

		handlerError := errors.New("handler error")

		page := newPage()
		_, err := page.addEventHandler(PageEventRequest, func(event PageEvent) error {
			return handlerError
		})
		require.NoError(t, err)

		for handle := range page.eventHandlersByName(PageEventRequest) {
			assert.ErrorIs(t, handle(PageEvent{}), handlerError)
		}
	})
}

func TestPageOn(t *testing.T) {
	t.Parallel()

	t.Run("nil handler", func(t *testing.T) {
		t.Parallel()

		p := &Page{}

		err := p.On("metric", nil)
		assert.Error(t, err)
		assert.ErrorContains(t, err, `"handler" argument cannot be nil`)
	})

	t.Run("valid handler", func(t *testing.T) {
		t.Parallel()

		p := &Page{
			eventHandlers: make(map[PageEventName][]pageEventHandlerRecord),
		}
		handler := func(PageEvent) error { return nil }

		err := p.On("metric", handler)
		assert.NoError(t, err)
		assert.Len(t, p.eventHandlers["metric"], 1)
	})
}

func TestPageNetworkOperationContext(t *testing.T) {
	t.Parallel()

	registry := metrics.NewRegistry()
	metricContext := func(name string) metrics.TagsAndMeta {
		return metrics.TagsAndMeta{
			Tags:     registry.RootTagSet().With("context", name),
			Metadata: map[string]string{"context": name},
		}
	}
	contextName := func(tagsAndMeta metrics.TagsAndMeta) string {
		name, _ := tagsAndMeta.Tags.Get("context")
		assert.Equal(t, name, tagsAndMeta.Metadata["context"])
		return name
	}

	p := &Page{}
	p.SetNetworkFallbackTagsAndMeta(metricContext("fallback"))
	tagsAndMeta, ok := p.getNetworkTagsAndMeta()
	require.True(t, ok)
	assert.Equal(t, "fallback", contextName(tagsAndMeta))

	firstFinishAndRetain, _ := p.BeginNetworkOperation(metricContext("first"))
	secondFinishAndRetain, _ := p.BeginNetworkOperation(metricContext("second"))

	tagsAndMeta, ok = p.getNetworkTagsAndMeta()
	require.True(t, ok)
	assert.Equal(t, "second", contextName(tagsAndMeta))

	firstFinishAndRetain()
	tagsAndMeta, ok = p.getNetworkTagsAndMeta()
	require.True(t, ok)
	assert.Equal(t, "second", contextName(tagsAndMeta))

	secondFinishAndRetain()
	secondFinishAndRetain()
	tagsAndMeta, ok = p.getNetworkTagsAndMeta()
	require.True(t, ok)
	assert.Equal(t, "second", contextName(tagsAndMeta))

	_, failedAbortAndDiscard := p.BeginNetworkOperation(metricContext("failed"))
	failedAbortAndDiscard()
	tagsAndMeta, ok = p.getNetworkTagsAndMeta()
	require.True(t, ok)
	assert.Equal(t, "second", contextName(tagsAndMeta))
}

func TestPageNetworkLoaderContextOutlivesUnrelatedCalls(t *testing.T) {
	t.Parallel()

	registry := metrics.NewRegistry()
	metricContext := func(name string) metrics.TagsAndMeta {
		return metrics.TagsAndMeta{Tags: registry.RootTagSet().With("context", name)}
	}
	contextName := func(tagsAndMeta metrics.TagsAndMeta) string {
		name, _ := tagsAndMeta.Tags.Get("context")
		return name
	}

	p := &Page{}
	navigationFinishAndRetain, _ := p.BeginNetworkOperation(metricContext("navigation"))
	tagsAndMeta, _, ok := p.getNetworkTagsAndMetaForRequest(
		cdp.FrameID("frame"), cdp.LoaderID("loader"), true, true,
	)
	require.True(t, ok)
	assert.Equal(t, "navigation", contextName(tagsAndMeta))
	navigationFinishAndRetain()

	inspectionFinishAndRetain, _ := p.BeginNetworkOperation(metricContext("inspection"))
	inspectionFinishAndRetain()

	tagsAndMeta, _, ok = p.getNetworkTagsAndMetaForRequest(
		cdp.FrameID("frame"), cdp.LoaderID("loader"), true, false,
	)
	require.True(t, ok)
	assert.Equal(t, "navigation", contextName(tagsAndMeta))

	tagsAndMeta, _, ok = p.getNetworkTagsAndMetaForRequest(
		cdp.FrameID("frame"), cdp.LoaderID("loader"), false, false,
	)
	require.True(t, ok)
	assert.Equal(t, "inspection", contextName(tagsAndMeta))

	p.clearNetworkLoaderContext(cdp.FrameID("frame"))
	tagsAndMeta, _, ok = p.getNetworkTagsAndMetaForRequest(
		cdp.FrameID("frame"), cdp.LoaderID("loader"), true, false,
	)
	require.True(t, ok)
	assert.Equal(t, "inspection", contextName(tagsAndMeta))
}
