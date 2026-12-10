package browser

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel/attribute"
	oteltrace "go.opentelemetry.io/otel/trace"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/chromium"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/common"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/env"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/k6ext"
	browsertrace "go.k6.io/k6/v2/internal/js/modules/k6/browser/trace"
	"go.k6.io/k6/v2/internal/js/taskqueue"

	k6event "go.k6.io/k6/v2/internal/event"
	k6trace "go.k6.io/k6/v2/internal/lib/trace"
	k6modules "go.k6.io/k6/v2/js/modules"
)

// errBrowserNotFoundInRegistry indicates that the browser instance
// for the iteration, which should have been initialized as a result
// of the IterStart event, has not been found in the registry. This
// might happen if browser type option is not set in scenario definition.
var errBrowserNotFoundInRegistry = errors.New("browser not found in registry. " +
	"make sure to set browser type option in scenario definition in order to use the browser module")

// errRemoteBrowserConnect wraps a failure to obtain a remote browser that is not
// the whole pool being down: in practice, giving up because the VU's context
// ended while we were still working through the pool. That says nothing about
// the script and does not hold for the next iteration, so it is reported to the
// iteration that asked for the browser rather than aborting the test run.
//
// A single unreachable browser does not reach here at all: connectRemoteBrowser
// moves on to the next one in the pool and the iteration carries on as normal.
var errRemoteBrowserConnect = errors.New("connecting to remote browser")

// errRemoteBrowserPoolDown reports that every browser in the pool refused the
// connection. That is not one bad browser but an unusable scenario, so it keeps
// aborting the test run rather than failing iteration after iteration in
// silence.
var errRemoteBrowserPoolDown = errors.New("all remote browsers are unreachable")

// remoteConnectBackoff is the pause between connection attempts. It is short on
// purpose: each attempt already carries the browser connect timeout, and the
// point of moving on is to reach a different browser in the pool rather than to
// wait for one to recover.
const remoteConnectBackoff = 500 * time.Millisecond

// pidRegistry keeps track of the launched browser process IDs.
type pidRegistry struct {
	mu  sync.RWMutex
	ids []int
}

// registerPid registers the launched browser process ID.
func (r *pidRegistry) registerPid(pid int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.ids = append(r.ids, pid)
}

// Pids returns the launched browser process IDs.
func (r *pidRegistry) Pids() []int {
	r.mu.RLock()
	defer r.mu.RUnlock()

	pids := make([]int, len(r.ids))
	copy(pids, r.ids)

	return pids
}

// remoteRegistry contains the details of the remote web browsers.
// At the moment it's the WS URLs.
type remoteRegistry struct {
	isRemote bool
	wsURLs   []string
}

// newRemoteRegistry will create a new RemoteRegistry. This will
// parse the K6_BROWSER_WS_URL env var to retrieve the defined
// list of WS URLs.
//
// K6_BROWSER_WS_URL can be defined as a single WS URL or a
// comma separated list of URLs.
func newRemoteRegistry(envLookup env.LookupFunc) (*remoteRegistry, error) {
	r := &remoteRegistry{}

	isRemote, wsURLs, err := checkForScenarios(envLookup)
	if err != nil {
		return nil, err
	}
	if isRemote {
		r.isRemote = isRemote
		r.wsURLs = wsURLs
		return r, nil
	}

	r.isRemote, r.wsURLs = checkForBrowserWSURLs(envLookup)

	return r, nil
}

func checkForBrowserWSURLs(envLookup env.LookupFunc) (bool, []string) {
	wsURL, isRemote := envLookup(env.WebSocketURLs)
	if !isRemote {
		return false, nil
	}

	if !strings.ContainsRune(wsURL, ',') {
		return true, []string{wsURL}
	}

	// If last parts element is a void string,
	// because WS URL contained an ending comma,
	// remove it
	parts := strings.Split(wsURL, ",")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}

	return true, parts
}

// checkForScenarios will parse the K6_INSTANCE_SCENARIOS env var if
// it has been defined.
func checkForScenarios(envLookup env.LookupFunc) (bool, []string, error) {
	scenariosJSON, isRemote := envLookup(env.InstanceScenarios)
	if !isRemote {
		return false, nil, nil
	}
	// prevent failing in unquoting empty string.
	if scenariosJSON == "" {
		return false, nil, nil
	}
	scenariosJSON, err := strconv.Unquote(scenariosJSON)
	if err != nil {
		return false, nil, fmt.Errorf("unqouting K6_INSTANCE_SCENARIOS: %w", err)
	}

	var scenarios []struct {
		ID       string `json:"id"`
		Browsers []struct {
			Handle string `json:"handle"`
		} `json:"browsers"`
	}
	if err := json.Unmarshal([]byte(scenariosJSON), &scenarios); err != nil {
		return false, nil, fmt.Errorf("parsing K6_INSTANCE_SCENARIOS: %w", err)
	}

	var wsURLs []string
	for _, s := range scenarios {
		for _, b := range s.Browsers {
			if strings.TrimSpace(b.Handle) == "" {
				continue
			}
			wsURLs = append(wsURLs, b.Handle)
		}
	}
	if len(wsURLs) == 0 {
		return false, wsURLs, nil
	}

	return true, wsURLs, nil
}

// isRemoteBrowser returns a WS URL and true when a WS URL is defined,
// otherwise it returns an empty string and false. If more than one
// WS URL was registered in newRemoteRegistry, a randomly chosen URL from
// the list in a round-robin fashion is selected and returned.
func (r *remoteRegistry) isRemoteBrowser() (string, bool) {
	if !r.isRemote {
		return "", false
	}

	// Choose a random WS URL from the provided list
	i, _ := rand.Int(rand.Reader, big.NewInt(int64(len(r.wsURLs))))
	wsURL := r.wsURLs[i.Int64()]

	return wsURL, true
}

// browserPool returns the registered WS URLs, ordered from a random offset so
// that VUs still spread themselves across the pool, as isRemoteBrowser's random
// pick does. Walking the result visits every browser exactly once, which is how
// connectRemoteBrowser can tell one unreachable browser from a pool that is
// entirely unreachable.
func (r *remoteRegistry) browserPool() []string {
	if !r.isRemote || len(r.wsURLs) == 0 {
		return nil
	}

	offset, _ := rand.Int(rand.Reader, big.NewInt(int64(len(r.wsURLs))))
	start := int(offset.Int64())

	pool := make([]string, 0, len(r.wsURLs))
	for i := range r.wsURLs {
		pool = append(pool, r.wsURLs[(start+i)%len(r.wsURLs)])
	}

	return pool
}

// browserRegistry stores a single VU browser instances
// indexed per iteration.
type browserRegistry struct {
	vu k6modules.VU

	tr     *tracesRegistry
	trInit sync.Once
	// nativeTracing is true when the native-tracing feature flag is enabled. k6 then starts
	// the iteration spans itself, and the browser spans are children of them, instead of
	// being part of iteration spans started by the browser module.
	nativeTracing  bool
	tracesMetadata map[string]string

	mu sync.RWMutex
	m  map[int64]*common.Browser
	// userManaged holds browsers created via chromium.connectOverCDP, keyed by
	// iteration. Unlike m (browsers k6 launches/connects from scenario options),
	// these are connected by the script at runtime. k6 still sweeps them on
	// IterEnd and Exit. A slice (not a single slot) so a repeat connect in the
	// same iteration does not clobber the first.
	userManaged map[int64][]*common.Browser
	// buildErr holds, per iteration, the reason a remote browser could not be
	// reached on IterStart. getBrowser hands it to the script so the iteration
	// fails with the real cause instead of "browser not found in registry".
	buildErr map[int64]error

	buildFn browserBuildFunc
}

type browserBuildFunc func(ctx, vuCtx context.Context) (*common.Browser, error)

// vuLogger returns the VU's logger, or a discarding one before the VU has any
// state. handleIterEvents runs on its own goroutine, so it can observe a VU that
// is not in an iteration yet.
func vuLogger(vu k6modules.VU) logrus.FieldLogger {
	if state := vu.State(); state != nil && state.Logger != nil {
		return state.Logger
	}

	discard := logrus.New()
	discard.SetOutput(io.Discard)

	return discard
}

// connectRemoteBrowser connects to a browser from the remote registry, walking
// the scenario's pool from a random offset and trying each browser at most once.
// The random offset keeps VUs spread across the pool; visiting every browser
// exactly once is what lets the caller tell a single unreachable browser, which
// only costs this iteration, from a pool that is unreachable in its entirety,
// which costs the test run.
//
// It returns errRemoteBrowserPoolDown, wrapping what each browser said, once the
// pool is exhausted, and stops early if ctx is done.
func connectRemoteBrowser(
	ctx context.Context,
	remote *remoteRegistry,
	connect func(wsURL string) (*common.Browser, error),
	backoff time.Duration,
	logger logrus.FieldLogger,
) (*common.Browser, error) {
	pool := remote.browserPool()
	if len(pool) == 0 {
		return nil, fmt.Errorf("%w: the pool is empty", errRemoteBrowserPoolDown)
	}

	failures := make([]error, 0, len(pool))
	for i, wsURL := range pool {
		b, err := connect(wsURL)
		if err == nil {
			if i > 0 {
				logger.Infof(
					"connected to remote browser %q after %d unreachable browser(s)", wsURL, i,
				)
			}

			return b, nil
		}

		// An initialization failure happens before any dialling and comes from
		// the configuration, not from the browser, so every browser and every
		// iteration would fail the same way. Return it unwrapped so the caller
		// keeps treating it as permanent.
		if errors.Is(err, chromium.ErrInit) {
			return nil, err
		}

		failures = append(failures, fmt.Errorf("%s: %w", wsURL, err))

		if i == len(pool)-1 {
			break
		}

		logger.Warnf(
			"remote browser %q is unreachable (%d of %d tried), trying the next one: %v",
			wsURL, i+1, len(pool), err,
		)

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w", ctx.Err(), errors.Join(failures...))
		case <-time.After(backoff):
		}
	}

	return nil, fmt.Errorf(
		"%w (%d tried): %w", errRemoteBrowserPoolDown, len(pool), errors.Join(failures...),
	)
}

// newBrowserRegistry should only take a background context, not a context from
// k6 (i.e. vu). The reason for this is that we want to control the chromium
// lifecycle with the k6 event system.
//
// The k6 event system gives this extension time to properly cleanup any running
// chromium subprocesses or connections to a remote chromium instance.
//
// A vu context (a context on an iteration) doesn't allow us to do this. Once k6
// closes a vu context, it basically pulls the rug from under the extensions feet.
func newBrowserRegistry(
	ctx context.Context,
	vu k6modules.VU,
	remote *remoteRegistry,
	pids *pidRegistry,
	tracesMetadata map[string]string,
) *browserRegistry {
	bt := chromium.NewBrowserType(vu)
	builder := func(ctx, vuCtx context.Context) (*common.Browser, error) {
		if _, isRemoteBrowser := remote.isRemoteBrowser(); isRemoteBrowser {
			connect := func(wsURL string) (*common.Browser, error) {
				return bt.Connect(ctx, vuCtx, wsURL) //nolint:wrapcheck
			}
			// vuCtx gates the retries, not ctx: ctx is deliberately
			// background-derived so the k6 event system owns the chromium
			// lifecycle, so waiting on it would never return and a VU cancelled
			// during ramp-down would still sit through the remaining attempts.
			// The connection itself still takes ctx, for that same lifecycle.
			b, err := connectRemoteBrowser(vuCtx, remote, connect, remoteConnectBackoff, vuLogger(vu))
			if err != nil {
				// Permanent failures keep aborting the run: a configuration
				// error, and a pool with nothing left answering in it. Only a
				// browser that failed while others still answer is demoted to
				// an iteration error, because the next iteration draws again
				// and may well get a working one.
				if errors.Is(err, chromium.ErrInit) || errors.Is(err, errRemoteBrowserPoolDown) {
					return nil, err //nolint:wrapcheck
				}

				return nil, fmt.Errorf("%w: %w", errRemoteBrowserConnect, err)
			}

			return b, nil
		}

		b, pid, err := bt.Launch(ctx, vuCtx)
		if err != nil {
			return nil, err //nolint:wrapcheck
		}
		pids.registerPid(pid)

		return b, nil
	}

	r := &browserRegistry{
		vu:             vu,
		tracesMetadata: tracesMetadata,
		m:              make(map[int64]*common.Browser),
		userManaged:    make(map[int64][]*common.Browser),
		buildErr:       make(map[int64]error),
		buildFn:        builder,
	}

	exitSubID, exitCh := vu.Events().Global.Subscribe(
		k6event.Exit,
	)
	iterSubID, eventsCh := vu.Events().Local.Subscribe(
		k6event.IterStart,
		k6event.IterEnd,
	)
	unsubscribe := func() {
		vu.Events().Local.Unsubscribe(iterSubID)
		vu.Events().Global.Unsubscribe(exitSubID)
	}

	go r.handleExitEvent(exitCh, unsubscribe)
	go r.handleIterEvents(ctx, eventsCh)

	return r
}

func (r *browserRegistry) handleIterEvents(
	ctx context.Context, eventsCh <-chan *k6event.Event,
) {
	var (
		ok   bool
		data k6event.IterData
	)

	for e := range eventsCh {
		// If the browser module is imported, NewModuleInstance runs for every VU, so
		// this registry subscribes to iteration events for every VU. At VU init we
		// cannot tell which scenario a VU belongs to (state is nil), so we cannot
		// subscribe selectively; we also cannot unsubscribe later, since a VU may be
		// reused by a later scenario that does use the browser.
		//
		// This handler used to skip non-browser iterations entirely (an early
		// `continue` when !isBrowserIter), because only managed browser scenarios had
		// anything to clean up. That is no longer safe: chromium.connectOverCDP lets a
		// script create a browser in any iteration, without options.browser. So we now
		// process every iteration event and gate only the managed-browser work
		// (buildFn on IterStart, deleteBrowser on IterEnd) behind isBrowserIter below;
		// the user-managed-browser sweep (closeUserManaged) and endIterationTrace run
		// unconditionally on IterEnd.

		// The context in the VU is not thread safe. It can
		// be safely accessed during an iteration but not
		// before one is started. This is why it is being
		// accessed and used here.
		vuCtx := k6ext.WithVU(r.vu.Context(), r.vu)

		if data, ok = e.Data.(k6event.IterData); !ok {
			e.Done()
			k6ext.Abortf(vuCtx, "unexpected iteration event data format: %v", e.Data)
			// Continue so we don't block the k6 event system producer.
			// Test will be aborted by k6, which will previously send the
			// 'Exit' event so browser resources cleanup can be guaranteed.
			continue
		}

		browserIter := isBrowserIter(r.vu)

		switch e.Type {
		case k6event.IterStart:
			// Managed browsers are only built for browser scenarios. Connected
			// (connectOverCDP) browsers are built lazily at connection time, so
			// there is nothing to do at IterStart for them.
			if !browserIter {
				break
			}

			// Because VU.State is nil when browser registry is initialized,
			// we have to initialize traces registry on the first VU iteration
			// so we can get access to the k6 TracerProvider.
			r.initTracesRegistry()

			// Wrap the tracer into the VU context to make it accessible for the
			// other components during the iteration that inherit the VU context.
			//
			// All browser APIs should work with the vu context, and allow the
			// k6 iteration control its lifecycle.
			tracedCtx := r.startIterationTrace(r.vu.Context(), data)

			b, err := r.buildFn(ctx, tracedCtx)
			if err != nil {
				// An unreachable remote browser fails this iteration only. The
				// browser runs outside k6, so a refused or timed-out connection
				// is an infrastructure fault that the next iteration, landing on
				// another browser from the pool, may not hit. Aborting the run
				// here would end a 34k-VU test over one unresponsive container,
				// and report it as if the user had stopped it.
				if errors.Is(err, errRemoteBrowserConnect) {
					// Recorded before Done: once the iteration is released it may
					// reach for the browser straight away, and it should find the
					// reason rather than errBrowserNotFoundInRegistry.
					r.setBuildErr(data.Iteration, err)
					vuLogger(r.vu).Warnf("iteration %d: %v", data.Iteration, err)
					e.Done()
					// Continue so we don't block the k6 event system producer.
					continue
				}
				e.Done()
				k6ext.Abortf(vuCtx, "error building browser on IterStart: %v", err)
				// Continue so we don't block the k6 event system producer.
				// Test will be aborted by k6, which will previously send the
				// 'Exit' event so browser resources cleanup can be guaranteed.
				continue
			}
			r.setBrowser(data.Iteration, b)
		case k6event.IterEnd:
			// Always sweep user-managed browsers and end any iteration trace,
			// even for non-browser iterations (connectOverCDP runs in
			// iterations without options.browser).
			if browserIter {
				r.deleteBrowser(data.Iteration)
			}
			r.closeUserManaged(data.Iteration)
			if r.tr != nil {
				r.tr.endIterationTrace(data.Iteration)
			}
		default:
			r.vu.State().Logger.Warnf("received unexpected event type: %v", e.Type)
		}

		e.Done()
	}
}

func (r *browserRegistry) handleExitEvent(exitCh <-chan *k6event.Event, unsubscribeFn func()) {
	var e *k6event.Event
	// Defers run LIFO: unsubscribeFn (registered second) runs before e.Done
	// (registered first). unsubscribeFn must complete before Done is signalled
	// so that by the time the caller's waitDone returns, the subscription is
	// already removed. Otherwise a concurrent Exit emission (e.g. from
	// t.Cleanup in tests) can be delivered to a closed goroutine, causing
	// e.Done to never be called and waitDone to block forever.
	defer func() {
		if e != nil {
			e.Done()
		}
	}()
	defer unsubscribeFn()

	var ok bool
	e, ok = <-exitCh
	if !ok {
		return
	}
	r.clear()

	// Stop traces registry before calling e.Done()
	// so we avoid a race condition between active spans
	// being flushed and test exiting
	r.stopTracesRegistry()
}

func (r *browserRegistry) setBrowser(id int64, b *common.Browser) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.m[id] = b
}

func (r *browserRegistry) getBrowser(id int64) (*common.Browser, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if b, ok := r.m[id]; ok {
		return b, nil
	}
	if err, ok := r.buildErr[id]; ok {
		return nil, err
	}

	return nil, errBrowserNotFoundInRegistry
}

// setBuildErr records why this iteration has no browser, so that the script
// gets the real reason when it reaches for one.
func (r *browserRegistry) setBuildErr(id int64, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.buildErr[id] = err
}

func (r *browserRegistry) deleteBrowser(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.buildErr, id)

	if b, ok := r.m[id]; ok {
		b.Close()
		delete(r.m, id)
	}
}

// This is only used in a test. Avoids having to manipulate the mutex in the
// test itself.
func (r *browserRegistry) browserCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.m)
}

func (r *browserRegistry) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()

	for id, b := range r.m {
		b.Close()
		delete(r.m, id)
	}
	clear(r.buildErr)
	for iter, browsers := range r.userManaged {
		for _, b := range browsers {
			b.Close()
		}
		delete(r.userManaged, iter)
	}
}

func (r *browserRegistry) trackUserManagedBrowser(iter int64, b *common.Browser) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.userManaged[iter] = append(r.userManaged[iter], b)
}

func (r *browserRegistry) untrackUserManagedBrowser(iter int64, b *common.Browser) {
	r.mu.Lock()
	defer r.mu.Unlock()

	s := r.userManaged[iter]
	for i, x := range s {
		if x == b {
			r.userManaged[iter] = append(s[:i], s[i+1:]...)
			break
		}
	}
	if len(r.userManaged[iter]) == 0 {
		delete(r.userManaged, iter)
	}
}

// userManagedIter returns the iteration a user-managed browser is tracked under
// and whether it is tracked at all. It's used to decide whether a browser
// mapping should expose close() (only user-managed browsers do).
func (r *browserRegistry) userManagedIter(b *common.Browser) (int64, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for iter, browsers := range r.userManaged {
		if slices.Contains(browsers, b) {
			return iter, true
		}
	}
	return 0, false
}

// closeUserManaged gracefully closes and removes all user-managed browsers for iter.
// Close is done outside the lock because it performs CDP round-trips.
func (r *browserRegistry) closeUserManaged(iter int64) {
	r.mu.Lock()
	browsers := r.userManaged[iter]
	delete(r.userManaged, iter)
	r.mu.Unlock()

	for _, b := range browsers {
		b.Close()
	}
}

// initTracesRegistry must only be called within an iteration execution,
// as it requires access to the k6 TracerProvider which is only accessible
// through the VU.State during the iteration execution time span.
func (r *browserRegistry) initTracesRegistry() {
	// Use a sync.Once so the traces registry is only initialized once
	// per VU, as that is the scope for both browser and traces registry.
	r.trInit.Do(func() {
		state := r.vu.State()
		r.tr = newTracesRegistry(
			browsertrace.NewTracer(state.TracerProvider, r.tracesMetadata),
		)
		r.nativeTracing = k6trace.NativeTracingEnabled(state.FeatureFlags)
	})
}

// startIterationTrace returns vuCtx wrapping the tracer and the span the browser spans of
// the iteration are children of.
//
// With the native-tracing feature flag, that is the iteration span started by k6, which
// vuCtx already carries, and the traces metadata is added to it. Otherwise, the browser
// module starts an iteration root span itself, or reuses the one it already started for
// that iteration, e.g. on a repeat connectOverCDP.
func (r *browserRegistry) startIterationTrace(vuCtx context.Context, data k6event.IterData) context.Context {
	tracerCtx := common.WithTracer(vuCtx, r.tr.tracer)
	if !r.nativeTracing {
		return r.tr.startIterationTrace(tracerCtx, data)
	}

	// The iteration span is owned and ended by k6. Setting the same attributes
	// again, e.g. on a repeat connectOverCDP, is harmless.
	oteltrace.SpanFromContext(vuCtx).SetAttributes(r.tr.tracer.Metadata()...)

	return tracerCtx
}

// startConnectTrace ensures the per-VU traces registry exists and returns a context
// carrying both the tracer and the iteration span, mirroring the IterStart path used by
// managed browsers, so browser API calls made over a connectOverCDP browser parent under
// the iteration trace.
func (r *browserRegistry) startConnectTrace(vuCtx context.Context, iter int64) context.Context {
	r.initTracesRegistry()

	// startIterationTrace already reuses an existing span for the same
	// iteration, so a repeat connect does not create a second root span.
	// Fill in the VU and scenario so connect-only iteration spans carry the
	// same test.vu/test.scenario attributes as the managed IterStart path.
	return r.startIterationTrace(vuCtx, k6event.IterData{
		Iteration:    iter,
		VUID:         r.vu.State().VUID,
		ScenarioName: k6ext.GetScenarioName(vuCtx),
	})
}

func (r *browserRegistry) stopTracesRegistry() {
	// Because traces registry is initialized on iterStart event, it is not
	// initialized for the initial NewModuleInstance call, whose VU does not
	// execute any iteration.
	if r.tr != nil {
		r.tr.stop()
	}
}

func isBrowserIter(vu k6modules.VU) bool {
	opts := k6ext.GetScenarioOpts(vu.Context(), vu)
	_, ok := opts["type"] // Check if browser type option is set
	return ok
}

// trace represents a traces registry entry which holds the
// root span for the trace and a context that wraps that span.
type trace struct {
	ctx      context.Context
	rootSpan oteltrace.Span
}

// tracesRegistry holds the traces for all iterations of a single VU.
type tracesRegistry struct {
	tracer *browsertrace.Tracer

	mu sync.Mutex
	m  map[int64]*trace
}

func newTracesRegistry(tracer *browsertrace.Tracer) *tracesRegistry {
	return &tracesRegistry{
		tracer: tracer,
		m:      make(map[int64]*trace),
	}
}

func (r *tracesRegistry) startIterationTrace(ctx context.Context, data k6event.IterData) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()

	if t, ok := r.m[data.Iteration]; ok {
		return t.ctx
	}

	spanCtx, span := r.tracer.Start(ctx, "iteration", oteltrace.WithAttributes(
		attribute.Int64("test.iteration.number", data.Iteration),
		attribute.Int64("test.vu", int64(data.VUID)), //nolint:gosec
		attribute.String("test.scenario", data.ScenarioName),
	))

	r.m[data.Iteration] = &trace{
		ctx:      spanCtx,
		rootSpan: span,
	}

	return spanCtx
}

func (r *tracesRegistry) endIterationTrace(iter int64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if t, ok := r.m[iter]; ok {
		t.rootSpan.End()
		delete(r.m, iter)
	}
}

func (r *tracesRegistry) stop() {
	// End all iteration traces
	r.mu.Lock()
	defer r.mu.Unlock()

	for k, v := range r.m {
		v.rootSpan.End()
		delete(r.m, k)
	}
}

// This is only used in a test. Avoids having to manipulate the mutex in the
// test itself.
func (r *tracesRegistry) iterationTracesCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.m)
}

func parseTracesMetadata(envLookup env.LookupFunc) (map[string]string, error) {
	var (
		ok bool
		v  string
		m  = make(map[string]string)
	)
	if v, ok = envLookup(env.TracesMetadata); !ok {
		return m, nil
	}

	for elem := range strings.SplitSeq(v, ",") {
		kv := strings.Split(elem, "=")
		if len(kv) != 2 {
			return nil, fmt.Errorf("%q is not a valid key=value metadata", elem)
		}
		m[kv[0]] = kv[1]
	}

	return m, nil
}

type taskQueueRegistry struct {
	vu k6modules.VU

	tqMu sync.Mutex
	tq   map[string]*taskqueue.TaskQueue
}

func newTaskQueueRegistry(vu k6modules.VU) *taskQueueRegistry {
	return &taskQueueRegistry{
		vu:   vu,
		tqMu: sync.Mutex{},
		tq:   make(map[string]*taskqueue.TaskQueue),
	}
}

// get will retrieve the taskqueue associated with the given targetID. If one
// doesn't exist then a new taskqueue will be created.
//
// ctx must be the context from the VU, so that we can automatically close the
// taskqueue when the iteration ends.
func (t *taskQueueRegistry) get(ctx context.Context, targetID string) *taskqueue.TaskQueue {
	t.tqMu.Lock()
	defer t.tqMu.Unlock()

	tq := t.tq[targetID]
	if tq == nil {
		tq = taskqueue.New(t.vu.RegisterCallback)
		t.tq[targetID] = tq

		// We want to ensure that the taskqueue is closed when the context is
		// closed.
		go func(ctx context.Context) {
			<-ctx.Done()

			tq.Close()
		}(ctx)
	}

	return tq
}

func (t *taskQueueRegistry) close(targetID string) {
	t.tqMu.Lock()
	defer t.tqMu.Unlock()

	tq := t.tq[targetID]
	if tq != nil {
		tq.Close()
		delete(t.tq, targetID)
	}
}
