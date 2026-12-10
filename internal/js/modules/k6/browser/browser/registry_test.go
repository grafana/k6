package browser

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grafana/sobek"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/chromium"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/common"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/env"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/k6ext/k6test"

	k6event "go.k6.io/k6/v2/internal/event"
	"go.k6.io/k6/v2/internal/features"
	k6trace "go.k6.io/k6/v2/internal/lib/trace"
)

func TestPidRegistry(t *testing.T) {
	t.Parallel()

	p := &pidRegistry{}

	var wg sync.WaitGroup
	iteration := 100
	expected := make([]int, 0, iteration)
	wg.Add(iteration)
	for i := range iteration {
		go func(i int) {
			p.registerPid(i)
			wg.Done()
		}(i)
		expected = append(expected, i)
	}

	wg.Wait()

	got := p.Pids()

	assert.ElementsMatch(t, expected, got)
}

func TestIsRemoteBrowser(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name                    string
		envVarName, envVarValue string
		expIsRemote             bool
		expValidWSURLs          []string
		expErr                  error
	}{
		{
			name:        "browser is not remote",
			envVarName:  "FOO",
			envVarValue: "BAR",
			expIsRemote: false,
		},
		{
			name:           "single WS URL",
			envVarName:     env.WebSocketURLs,
			envVarValue:    "WS_URL",
			expIsRemote:    true,
			expValidWSURLs: []string{"WS_URL"},
		},
		{
			name:           "multiple WS URL",
			envVarName:     env.WebSocketURLs,
			envVarValue:    "WS_URL_1,WS_URL_2,WS_URL_3",
			expIsRemote:    true,
			expValidWSURLs: []string{"WS_URL_1", "WS_URL_2", "WS_URL_3"},
		},
		{
			name:           "ending comma is handled",
			envVarName:     env.WebSocketURLs,
			envVarValue:    "WS_URL_1,WS_URL_2,",
			expIsRemote:    true,
			expValidWSURLs: []string{"WS_URL_1", "WS_URL_2"},
		},
		{
			name:           "void string does not panic",
			envVarName:     env.WebSocketURLs,
			envVarValue:    "",
			expIsRemote:    true,
			expValidWSURLs: []string{""},
		},
		{
			name:           "comma does not panic",
			envVarName:     env.WebSocketURLs,
			envVarValue:    ",",
			expIsRemote:    true,
			expValidWSURLs: []string{""},
		},
		{
			name:           "read a single scenario with a single ws url",
			envVarName:     env.InstanceScenarios,
			envVarValue:    `[{"id": "one","browsers": [{ "handle": "WS_URL_1" }]}]`,
			expIsRemote:    true,
			expValidWSURLs: []string{"WS_URL_1"},
		},
		{
			name:           "read a single scenario with a two ws urls",
			envVarName:     env.InstanceScenarios,
			envVarValue:    `[{"id": "one","browsers": [{"handle": "WS_URL_1"}, {"handle": "WS_URL_2"}]}]`,
			expIsRemote:    true,
			expValidWSURLs: []string{"WS_URL_1", "WS_URL_2"},
		},
		{
			name:       "read two scenarios with multiple ws urls",
			envVarName: env.InstanceScenarios,
			envVarValue: `[
				{"id": "one","browsers": [{"handle": "WS_URL_1"}, {"handle": "WS_URL_2"}]},
				{"id": "two","browsers": [{"handle": "WS_URL_3"}, {"handle": "WS_URL_4"}]}
			]`,
			expIsRemote:    true,
			expValidWSURLs: []string{"WS_URL_1", "WS_URL_2", "WS_URL_3", "WS_URL_4"},
		},
		{
			name:           "read scenarios without any ws urls",
			envVarName:     env.InstanceScenarios,
			envVarValue:    `[{"id": "one","browsers": [{}]}]`,
			expIsRemote:    false,
			expValidWSURLs: []string{""},
		},
		{
			name:           "read scenarios without any browser objects",
			envVarName:     env.InstanceScenarios,
			envVarValue:    `[{"id": "one"}]`,
			expIsRemote:    false,
			expValidWSURLs: []string{""},
		},
		{
			name:        "read empty scenarios",
			envVarName:  env.InstanceScenarios,
			envVarValue: ``,
			expErr:      errors.New("parsing K6_INSTANCE_SCENARIOS: unexpected end of JSON input"),
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			lookup := func(key string) (string, bool) {
				v := tc.envVarValue
				if tc.envVarName == "K6_INSTANCE_SCENARIOS" {
					v = strconv.Quote(v)
				}
				if key == tc.envVarName {
					return v, true
				}
				return "", false
			}

			rr, err := newRemoteRegistry(lookup)
			if tc.expErr != nil {
				assert.Error(t, tc.expErr, err)
				return
			}
			assert.NoError(t, err)

			wsURL, isRemote := rr.isRemoteBrowser()
			require.Equal(t, tc.expIsRemote, isRemote)
			if isRemote {
				require.Contains(t, tc.expValidWSURLs, wsURL)
			}
		})
	}

	t.Run("K6_INSTANCE_SCENARIOS should override K6_BROWSER_WS_URL", func(t *testing.T) {
		t.Parallel()

		lookup := func(key string) (string, bool) {
			switch key {
			case env.WebSocketURLs:
				return "WS_URL_1", true
			case env.InstanceScenarios:
				return strconv.Quote(`[{"id": "one","browsers": [{ "handle": "WS_URL_2" }]}]`), true
			default:
				return "", false
			}
		}

		rr, err := newRemoteRegistry(lookup)
		assert.NoError(t, err)

		wsURL, isRemote := rr.isRemoteBrowser()

		require.Equal(t, true, isRemote)
		require.Equal(t, "WS_URL_2", wsURL)
	})
}

func TestBrowserRegistry(t *testing.T) {
	t.Parallel()

	remoteRegistry, err := newRemoteRegistry(func(key string) (string, bool) {
		// No env vars
		return "", false
	})
	require.NoError(t, err)

	t.Run("init_and_close_browsers_on_iter_events", func(t *testing.T) {
		t.Parallel()

		var (
			vu              = k6test.NewVU(t)
			browserRegistry = newBrowserRegistry(context.Background(), vu, remoteRegistry, &pidRegistry{}, nil)
		)

		vu.ActivateVU()

		// Send a few IterStart events
		vu.StartIteration(t, k6test.WithIteration(0))
		vu.StartIteration(t, k6test.WithIteration(1))
		vu.StartIteration(t, k6test.WithIteration(2))

		// Verify browsers are initialized
		assert.Equal(t, 3, browserRegistry.browserCount())

		// Verify iteration traces are started
		assert.Equal(t, 3, browserRegistry.tr.iterationTracesCount())

		// Send IterEnd events
		vu.EndIteration(t, k6test.WithIteration(0))
		vu.EndIteration(t, k6test.WithIteration(1))
		vu.EndIteration(t, k6test.WithIteration(2))

		// Verify there are no browsers left
		assert.Equal(t, 0, browserRegistry.browserCount())

		// Verify iteration traces have been ended
		assert.Equal(t, 0, browserRegistry.tr.iterationTracesCount())
	})

	t.Run("close_browsers_on_exit_event", func(t *testing.T) {
		t.Parallel()

		var (
			vu              = k6test.NewVU(t)
			browserRegistry = newBrowserRegistry(context.Background(), vu, remoteRegistry, &pidRegistry{}, nil)
		)

		vu.ActivateVU()

		// Send a few IterStart events
		vu.StartIteration(t, k6test.WithIteration(0))
		vu.StartIteration(t, k6test.WithIteration(1))
		vu.StartIteration(t, k6test.WithIteration(2))

		// Verify browsers are initialized
		assert.Equal(t, 3, browserRegistry.browserCount())

		// Send Exit event
		events, ok := vu.EventsField.Global.(*k6event.System)
		require.True(t, ok, "want *k6event.System; got %T", events)
		waitDone := events.Emit(&k6event.Event{
			Type: k6event.Exit,
		})
		require.NoError(t, waitDone(context.Background()), "error waiting on Exit done")

		// Verify there are no browsers left
		assert.Equal(t, 0, browserRegistry.browserCount())
	})

	t.Run("skip_on_non_browser_vu", func(t *testing.T) {
		t.Parallel()

		var (
			vu              = k6test.NewVU(t)
			browserRegistry = newBrowserRegistry(context.Background(), vu, remoteRegistry, &pidRegistry{}, nil)
		)

		vu.ActivateVU()

		// Unset browser type option in scenario options in order to represent that VU is not
		// a browser test VU
		delete(vu.StateField.Options.Scenarios["default"].GetScenarioOptions().Browser, "type")

		vu.StartIteration(t, k6test.WithIteration(0))

		// Verify there are no browsers
		assert.Equal(t, 0, browserRegistry.browserCount())
	})

	// This test ensures that the chromium browser's lifecycle is not controlled
	// by the vu context.
	t.Run("dont_close_browser_on_vu_context_close", func(t *testing.T) {
		t.Parallel()

		vu := k6test.NewVU(t)
		var cancel context.CancelFunc
		vu.CtxField, cancel = context.WithCancel(vu.CtxField)
		browserRegistry := newBrowserRegistry(context.Background(), vu, remoteRegistry, &pidRegistry{}, nil)

		vu.ActivateVU()

		// Send a few IterStart events
		vu.StartIteration(t, k6test.WithIteration(0))

		// Verify browsers are initialized
		assert.Equal(t, 1, browserRegistry.browserCount())

		// Cancel the "iteration" by closing the context.
		cancel()

		// Verify browsers are still alive
		assert.Equal(t, 1, browserRegistry.browserCount())

		// Do cleanup by sending the Exit event
		events, ok := vu.EventsField.Global.(*k6event.System)
		require.True(t, ok, "want *k6event.System; got %T", events)
		waitDone := events.Emit(&k6event.Event{
			Type: k6event.Exit,
		})
		require.NoError(t, waitDone(context.Background()), "error waiting on Exit done")

		// Verify there are no browsers left
		assert.Equal(t, 0, browserRegistry.browserCount())
	})

	// IterEnd must be a no-op for a non-browser iteration that never called
	// chromium.connectOverCDP: nothing was built (IterStart is skipped), nothing
	// is tracked in userManaged, and the traces registry was never initialized.
	// This locks in the `if r.tr != nil` guard and the unconditional
	// closeUserManaged sweep on IterEnd — without them, IterEnd would panic here.
	t.Run("iterend_noop_on_bare_non_browser_iter", func(t *testing.T) {
		t.Parallel()

		var (
			vu              = k6test.NewVU(t)
			browserRegistry = newBrowserRegistry(context.Background(), vu, remoteRegistry, &pidRegistry{}, nil)
		)

		vu.ActivateVU()

		// Unset the browser type option so this represents a non-browser VU.
		delete(vu.StateField.Options.Scenarios["default"].GetScenarioOptions().Browser, "type")

		vu.StartIteration(t, k6test.WithIteration(0))

		// Nothing built and no traces registry: IterStart is skipped entirely for
		// a non-browser iter, and connectOverCDP (which would init the registry)
		// was never called.
		require.Equal(t, 0, browserRegistry.browserCount())
		require.Nil(t, browserRegistry.tr, "traces registry must not be initialized for a bare non-browser iter")

		// The regression under test: IterEnd reaches closeUserManaged (nothing
		// tracked) and the trace guard (r.tr is nil). Neither may panic.
		require.NotPanics(t, func() {
			vu.EndIteration(t, k6test.WithIteration(0))
		})

		require.Equal(t, 0, browserRegistry.browserCount())
		require.Nil(t, browserRegistry.tr, "traces registry must remain uninitialized after IterEnd")
	})
}

func TestStartConnectTraceAttributes(t *testing.T) {
	t.Parallel()

	rec := k6test.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))

	vu := k6test.NewVU(t, k6test.WithTracerProvider(tp))
	vu.ActivateVU()
	vu.StartIteration(t)
	vu.State().VUID = 42 // non-zero so the test.vu assertion is meaningful

	r := &browserRegistry{
		vu:          vu,
		m:           make(map[int64]*common.Browser),
		userManaged: make(map[int64][]*common.Browser),
	}
	r.startConnectTrace(vu.Context(), vu.State().Iteration)

	span, ok := rec.Find("iteration")
	require.True(t, ok, "expected an 'iteration' root span")
	require.Equal(t, int64(42), span.AttrInt64(t, "test.vu"))
	require.Equal(t, "default", span.AttrString(t, "test.scenario"))
}

func TestStartConnectTraceNativeTracing(t *testing.T) {
	t.Parallel()

	rec := k6test.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))

	vu := k6test.NewVU(t, k6test.WithTracerProvider(tp))
	vu.ActivateVU()
	vu.State().FeatureFlags = &features.Flags{NativeTracing: true}
	// With the feature flag, k6 starts the iteration span and the VU context carries it.
	_, iterSpan := tp.Tracer("k6").Start(context.Background(), k6trace.SpanIteration)
	vu.CtxField = oteltrace.ContextWithSpan(vu.CtxField, iterSpan)

	r := &browserRegistry{
		vu:             vu,
		tracesMetadata: map[string]string{"meta": "value"},
		m:              make(map[int64]*common.Browser),
		userManaged:    make(map[int64][]*common.Browser),
	}
	ctx := r.startConnectTrace(vu.Context(), vu.State().Iteration)
	// Connecting again in the same iteration must not start a span either.
	r.startConnectTrace(vu.Context(), vu.State().Iteration)
	require.Equal(t, 0, r.tr.iterationTracesCount(), "the browser must not start iteration spans")

	// The browser API spans are children of the k6 iteration span.
	tracer := common.GetTracer(ctx)
	require.NotNil(t, tracer, "tracer must be wired into the context")
	_, apiSpan := tracer.TraceAPICall(ctx, "target", "browser.newPage")
	apiSpan.End()
	newPage, ok := rec.Find("browser.newPage")
	require.True(t, ok)
	assert.Equal(t, iterSpan.SpanContext().SpanID(), newPage.ParentID)
	assert.Equal(t, iterSpan.SpanContext().TraceID(), newPage.TraceID)

	// The traces metadata is added to the k6 iteration span.
	ro, ok := iterSpan.(sdktrace.ReadOnlySpan)
	require.True(t, ok)
	assert.Contains(t, ro.Attributes(), attribute.String("meta", "value"))

	// The iteration span is owned by k6, the browser must not end it at IterEnd.
	r.tr.endIterationTrace(vu.State().Iteration)
	assert.False(t, rec.IsEnded(iterSpan.SpanContext().SpanID()))
	iterSpan.End()
}

func TestParseTracesMetadata(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name        string
		env         map[string]string
		expMetadata map[string]string
		expErrMssg  string
	}{
		{
			name:        "no metadata",
			env:         make(map[string]string),
			expMetadata: make(map[string]string),
		},
		{
			name: "one metadata field",
			env: map[string]string{
				"K6_BROWSER_TRACES_METADATA": "meta=value",
			},
			expMetadata: map[string]string{
				"meta": "value",
			},
		},
		{
			name: "one metadata field finishing in comma",
			env: map[string]string{
				"K6_BROWSER_TRACES_METADATA": "meta=value,",
			},
			expMetadata: map[string]string{
				"meta": "value",
			},
		},
		{
			name: "multiple metadata fields",
			env: map[string]string{
				"K6_BROWSER_TRACES_METADATA": "meta1=value1,meta2=value2",
			},
			expMetadata: map[string]string{
				"meta1": "value1",
				"meta2": "value2",
			},
		},
		{
			name: "multiple metadata fields finishing in comma",
			env: map[string]string{
				"K6_BROWSER_TRACES_METADATA": "meta1=value1,meta2=value2,",
			},
			expMetadata: map[string]string{
				"meta1": "value1",
				"meta2": "value2",
			},
		},
		{
			name: "invalid metadata",
			env: map[string]string{
				"K6_BROWSER_TRACES_METADATA": "thisIsInvalid",
			},
			expErrMssg: "is not a valid key=value metadata",
		},
		{
			name: "invalid metadata void",
			env: map[string]string{
				"K6_BROWSER_TRACES_METADATA": "",
			},
			expErrMssg: "is not a valid key=value metadata",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lookup := func(key string) (string, bool) {
				v, ok := tc.env[key]
				return v, ok
			}
			metadata, err := parseTracesMetadata(lookup)
			if err != nil {
				assert.ErrorContains(t, err, tc.expErrMssg)
				return
			}
			assert.Equal(t, tc.expMetadata, metadata)
		})
	}
}

func TestConnectRemoteBrowser(t *testing.T) {
	t.Parallel()

	// newRemote builds a registry serving the given WS URLs.
	newRemote := func(tb testing.TB, urls ...string) *remoteRegistry {
		tb.Helper()

		r, err := newRemoteRegistry(func(key string) (string, bool) {
			if key == env.InstanceScenarios {
				return "", false
			}
			return strings.Join(urls, ","), true
		})
		require.NoError(tb, err)
		require.True(tb, r.isRemote, "registry must serve remote browsers")

		return r
	}

	discard := vuLogger(k6test.NewVU(t))

	t.Run("succeeds_on_first_attempt", func(t *testing.T) {
		t.Parallel()

		var attempts int
		connect := func(string) (*common.Browser, error) {
			attempts++
			return nil, nil //nolint:nilnil // the registry never dereferences it here
		}

		_, err := connectRemoteBrowser(context.Background(), newRemote(t, "WS_URL_1"), connect, 0, discard)

		require.NoError(t, err)
		assert.Equal(t, 1, attempts, "a connection that works must not be retried")
	})

	// One dead browser in a healthy pool costs the iteration nothing: the walk
	// moves on and the iteration gets a working browser.
	t.Run("moves_on_when_one_browser_is_unreachable", func(t *testing.T) {
		t.Parallel()

		var attempts int
		connect := func(string) (*common.Browser, error) {
			attempts++
			if attempts == 1 {
				return nil, errors.New("i/o timeout")
			}
			return nil, nil //nolint:nilnil // the registry never dereferences it here
		}

		_, err := connectRemoteBrowser(
			context.Background(), newRemote(t, "WS_URL_1", "WS_URL_2", "WS_URL_3"), connect, 0, discard,
		)

		require.NoError(t, err)
		assert.Equal(t, 2, attempts, "the walk must stop at the first browser that answers")
	})

	// Every browser is tried exactly once, so that exhausting the pool is
	// evidence that the pool really is down rather than that we were unlucky.
	t.Run("tries_every_browser_exactly_once", func(t *testing.T) {
		t.Parallel()

		urls := []string{"WS_URL_1", "WS_URL_2", "WS_URL_3", "WS_URL_4"}

		var tried []string
		connect := func(wsURL string) (*common.Browser, error) {
			tried = append(tried, wsURL)
			return nil, errors.New("i/o timeout")
		}

		_, err := connectRemoteBrowser(context.Background(), newRemote(t, urls...), connect, 0, discard)

		require.Error(t, err)
		assert.ElementsMatch(t, urls, tried, "every browser must be tried, and none of them twice")
	})

	// An initialization failure is a configuration problem, not an unreachable
	// browser: retrying it cannot help, and demoting it to an iteration error
	// would let a misconfigured run finish green.
	t.Run("does_not_retry_an_initialization_failure", func(t *testing.T) {
		t.Parallel()

		var attempts int
		connect := func(string) (*common.Browser, error) {
			attempts++
			return nil, fmt.Errorf("%w: unsupported browser type", chromium.ErrInit)
		}

		_, err := connectRemoteBrowser(context.Background(), newRemote(t, "WS_URL_1"), connect, 0, discard)

		require.Error(t, err)
		assert.Equal(t, 1, attempts, "a permanent failure must not be retried")
		assert.ErrorIs(t, err, chromium.ErrInit, "the caller must be able to recognize it as permanent")
		assert.NotErrorIs(t, err, errRemoteBrowserConnect, "it must not be demoted to an iteration error")
	})

	// A pool with nothing answering in it is an unusable scenario, not one bad
	// browser, so it must be reported as permanent: failing iteration after
	// iteration instead would let the run finish green with every iteration
	// broken. See the exit-code discussion on grafana/k6#5492.
	t.Run("reports_the_pool_as_down_when_no_browser_answers", func(t *testing.T) {
		t.Parallel()

		urls := []string{"WS_URL_1", "WS_URL_2", "WS_URL_3"}

		connect := func(wsURL string) (*common.Browser, error) {
			return nil, fmt.Errorf("i/o timeout on %s", wsURL)
		}

		_, err := connectRemoteBrowser(context.Background(), newRemote(t, urls...), connect, 0, discard)

		require.Error(t, err)
		assert.ErrorIs(t, err, errRemoteBrowserPoolDown, "the caller must recognize this as permanent")
		assert.NotErrorIs(t, err, errRemoteBrowserConnect, "it must not be demoted to an iteration error")
		assert.ErrorContains(t, err, strconv.Itoa(len(urls)), "the error must say how many were tried")
		for _, wsURL := range urls {
			assert.ErrorContains(t, err, wsURL, "every browser's failure must reach the caller")
		}
	})

	// A VU cancelled during ramp-down must not abort the run: it has simply gone
	// away, which says nothing about the pool.
	t.Run("stops_when_the_context_is_done", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())

		var attempts int
		connect := func(string) (*common.Browser, error) {
			attempts++
			cancel()
			return nil, errors.New("i/o timeout")
		}

		_, err := connectRemoteBrowser(
			ctx, newRemote(t, "WS_URL_1", "WS_URL_2", "WS_URL_3"), connect, time.Minute, discard,
		)

		require.ErrorIs(t, err, context.Canceled)
		assert.NotErrorIs(t, err, errRemoteBrowserPoolDown, "a cancelled VU must not abort the run")
		assert.Equal(t, 1, attempts, "a cancelled context must not be waited out")
	})
}

// browserPool must keep spreading VUs over the pool the way isRemoteBrowser's
// random pick does, while still covering every browser exactly once. Walking
// from a fixed index would send every VU to the same browser first.
func TestRemoteRegistryBrowserPool(t *testing.T) {
	t.Parallel()

	urls := []string{"WS_URL_1", "WS_URL_2", "WS_URL_3", "WS_URL_4"}

	r, err := newRemoteRegistry(func(key string) (string, bool) {
		if key == env.InstanceScenarios {
			return "", false
		}
		return strings.Join(urls, ","), true
	})
	require.NoError(t, err)

	firsts := make(map[string]struct{})
	for range 50 {
		pool := r.browserPool()
		require.ElementsMatch(t, urls, pool, "the pool must hold every browser exactly once")
		firsts[pool[0]] = struct{}{}
	}

	assert.Greater(t, len(firsts), 1, "the walk must not always start at the same browser")
}

// A browser the VU cannot reach must fail that iteration and leave the test run
// alone. Before grafana/k6#5492 was fixed, any build failure on IterStart called
// k6ext.Abortf, which interrupts the runtime and ends the whole run — reported
// downstream as if the user had stopped it.
func TestBrowserRegistryIterStartBuildFailure(t *testing.T) {
	t.Parallel()

	remote, err := newRemoteRegistry(func(string) (string, bool) { return "", false })
	require.NoError(t, err)

	newRegistry := func(tb testing.TB, buildErr error) (*k6test.VU, *browserRegistry) {
		tb.Helper()

		vu := k6test.NewVU(tb)
		r := newBrowserRegistry(context.Background(), vu, remote, &pidRegistry{}, nil)
		// Replaced before the VU is activated, so the channel send in
		// StartIteration orders this write before the handler's read.
		r.buildFn = func(context.Context, context.Context) (*common.Browser, error) {
			return nil, buildErr
		}
		vu.ActivateVU()

		return vu, r
	}

	t.Run("unreachable_remote_browser_fails_only_the_iteration", func(t *testing.T) {
		t.Parallel()

		cause := fmt.Errorf("%w: context canceled: WS_URL_1: i/o timeout", errRemoteBrowserConnect)
		vu, r := newRegistry(t, cause)

		vu.StartIteration(t, k6test.WithIteration(0))

		// The run continues: an interrupted runtime would fail this.
		_, err := vu.Runtime().RunString("1+1")
		require.NoError(t, err, "the test run must not be aborted by an unreachable browser")

		assert.Equal(t, 0, r.browserCount())

		// The iteration that asked for a browser gets the real reason, not
		// "browser not found in registry".
		_, err = r.getBrowser(0)
		require.ErrorIs(t, err, errRemoteBrowserConnect)
		assert.ErrorContains(t, err, "i/o timeout")

		// And it is not held against the next iteration.
		vu.EndIteration(t, k6test.WithIteration(0))
		_, err = r.getBrowser(0)
		assert.ErrorIs(t, err, errBrowserNotFoundInRegistry)
	})

	// The counterpart: when the whole pool is down there is no working browser
	// to fail over to, so the run must still stop rather than complete with
	// every iteration broken and a zero exit code.
	t.Run("an_unreachable_pool_aborts_the_run", func(t *testing.T) {
		t.Parallel()

		cause := fmt.Errorf("%w (3 tried): i/o timeout", errRemoteBrowserPoolDown)
		vu, _ := newRegistry(t, cause)

		vu.StartIteration(t, k6test.WithIteration(0))

		require.Eventually(t, func() bool {
			var interrupted *sobek.InterruptedError
			_, err := vu.Runtime().RunString("1+1")

			return errors.As(err, &interrupted)
		}, time.Second, 10*time.Millisecond, "an unusable pool must abort the test run")
	})

	t.Run("other_build_failures_still_abort_the_run", func(t *testing.T) {
		t.Parallel()

		vu, r := newRegistry(t, errors.New("launching browser: executable file not found"))

		vu.StartIteration(t, k6test.WithIteration(0))

		// A browser k6 cannot launch will not appear on the next iteration
		// either, so aborting remains the right call. Abortf runs after the
		// iteration event is released, so give it a moment to land.
		require.Eventually(t, func() bool {
			var interrupted *sobek.InterruptedError
			_, err := vu.Runtime().RunString("1+1")

			return errors.As(err, &interrupted)
		}, time.Second, 10*time.Millisecond, "a permanent failure must still abort the run")

		_, err := r.getBrowser(0)
		assert.ErrorIs(t, err, errBrowserNotFoundInRegistry, "no build error is recorded for an aborting failure")
	})
}
