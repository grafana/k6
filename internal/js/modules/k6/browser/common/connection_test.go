package common

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/log"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/tests/ws"

	"github.com/chromedp/cdproto"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConnection(t *testing.T) {
	t.Parallel()

	server := ws.NewServer(t, ws.WithEchoHandler("/echo"))

	t.Run("connect", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		url, _ := url.Parse(server.ServerHTTP.URL)
		wsURL := fmt.Sprintf("ws://%s/echo", url.Host)
		conn, err := NewConnection(ctx, wsURL, log.NewNullLogger(), nil)
		conn.Close()

		require.NoError(t, err)
	})
}

func TestConnectionClosureAbnormal(t *testing.T) {
	t.Parallel()

	server := ws.NewServer(t, ws.WithClosureAbnormalHandler("/closure-abnormal"))

	t.Run("closure abnormal", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		url, _ := url.Parse(server.ServerHTTP.URL)
		wsURL := fmt.Sprintf("ws://%s/closure-abnormal", url.Host)
		conn, err := NewConnection(ctx, wsURL, log.NewNullLogger(), nil)

		if assert.NoError(t, err) {
			action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
			err := action.Do(ctx, conn)
			require.ErrorContains(t, err, "websocket: close 1006 (abnormal closure): unexpected EOF")
		}
	})
}

func TestConnectionSendRecv(t *testing.T) {
	t.Parallel()

	server := ws.NewServer(t, ws.WithCDPHandler("/cdp", ws.CDPDefaultHandler, nil))

	t.Run("send command with empty reply", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		url, _ := url.Parse(server.ServerHTTP.URL)
		wsURL := fmt.Sprintf("ws://%s/cdp", url.Host)
		conn, err := NewConnection(ctx, wsURL, log.NewNullLogger(), nil)

		if assert.NoError(t, err) {
			action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
			err := action.Do(ctx, conn)
			require.NoError(t, err)
		}
	})
}

// attachedToTargetEvent returns a Target.attachedToTarget event payload for
// a paused target, as the browser sends when auto-attaching a new target.
func attachedToTargetEvent(sessionID target.SessionID, targetType, browserContextID string) string {
	return fmt.Sprintf(`
	{
		"sessionId": %q,
		"targetInfo": {
			"targetId": "target_id_0123456789",
			"type": %q,
			"title": "",
			"url": "about:blank",
			"attached": true,
			"browserContextId": %q
		},
		"waitingForDebugger": true
	}`, sessionID, targetType, browserContextID)
}

// resumeRespondedSentinel marks, in the received stream, the moment the
// server wrote its response to Runtime.runIfWaitingForDebugger. Anything
// the client sends after seeing that response arrives later in the stream.
const resumeRespondedSentinel = cdproto.MethodType("test:resume-responded")

// newAttachedToTargetServer starts a fake CDP websocket server that records
// every command it receives and emits the given Target.attachedToTarget
// event when the client sends Target.setDiscoverTargets. The response to
// Runtime.runIfWaitingForDebugger is delayed by resumeDelay, and a
// resumeRespondedSentinel is recorded when it is written.
func newAttachedToTargetServer(
	t *testing.T, attachedEvent string, resumeDelay time.Duration,
) (string, chan cdproto.Message) {
	t.Helper()

	received := make(chan cdproto.Message, 16)
	handler := func(conn *websocket.Conn, msg *cdproto.Message, writeCh chan cdproto.Message, done chan struct{}) {
		if msg.Method == "" {
			return
		}
		received <- *msg
		switch msg.Method {
		case cdproto.MethodType(cdproto.CommandTargetSetDiscoverTargets):
			writeCh <- cdproto.Message{
				Method: cdproto.EventTargetAttachedToTarget,
				Params: jsontext.Value(attachedEvent),
			}
			writeCh <- cdproto.Message{
				ID:     msg.ID,
				Result: jsontext.Value([]byte("{}")),
			}
		case cdproto.MethodType(cdpruntime.CommandRunIfWaitingForDebugger):
			response := cdproto.Message{
				ID:        msg.ID,
				SessionID: msg.SessionID,
				Result:    jsontext.Value([]byte("{}")),
			}
			// Respond asynchronously so a delayed response does not also
			// delay reading the messages the client sends in the meantime.
			go func() {
				select {
				case <-time.After(resumeDelay):
				case <-done:
					return
				}
				received <- cdproto.Message{Method: resumeRespondedSentinel}
				select {
				case writeCh <- response:
				case <-done:
				}
			}()
		}
	}

	server := ws.NewServer(t, ws.WithCDPHandler("/cdp", handler, nil))
	u, err := url.Parse(server.ServerHTTP.URL)
	require.NoError(t, err)

	return fmt.Sprintf("ws://%s/cdp", u.Host), received
}

// requireResumeThenDetach consumes the server-received messages until the
// rejected target's session is detached from, asserting the client resumed
// the target, awaited the server's response, and only then detached, with
// both commands correctly addressed.
func requireResumeThenDetach(t *testing.T, received <-chan cdproto.Message, sid target.SessionID) {
	t.Helper()

	timeout := time.After(5 * time.Second)
	var sawResume, sawResponse bool
	for {
		select {
		case msg := <-received:
			switch msg.Method {
			case cdproto.MethodType(cdpruntime.CommandRunIfWaitingForDebugger):
				// The resume targets the paused session directly.
				require.Equal(t, sid, msg.SessionID)
				sawResume = true
			case resumeRespondedSentinel:
				sawResponse = true
			case cdproto.MethodType(target.CommandDetachFromTarget):
				// Target.detachFromTarget is a browser-level command: the
				// session goes in the params, not in the message session ID.
				require.Empty(t, msg.SessionID)
				var params target.DetachFromTargetParams
				require.NoError(t, jsonv2.Unmarshal(msg.Params, &params, defaultJSONV2Options))
				require.Equal(t, sid, params.SessionID)
				require.True(t, sawResume, "expected Runtime.runIfWaitingForDebugger before the detach")
				require.True(t, sawResponse,
					"expected the detach to be sent only after the resume response was written")
				return
			}
		case <-timeout:
			t.Fatal("timed out waiting for the rejected target to be released")
		}
	}
}

// TestConnectionRejectedTarget ensures a target rejected by the attach filter
// is resumed and then detached from. The browser keeps a new target paused
// until every client attached with waitForDebuggerOnStart releases it.
// Detaching should be enough to release the hold, but the browser has a bug
// where a detached target can stay paused, so the resume must come first —
// the same workaround Playwright uses (crConnection.ts, CRSession.detach).
// Wire order is not enough: only awaiting the response guarantees the
// browser processed the resume before the detach, so the server delays the
// resume response to catch a client that does not wait for it.
func TestConnectionRejectedTarget(t *testing.T) {
	t.Parallel()

	const rejectedSessionID = target.SessionID("session_id_0123456789")

	wsURL, received := newAttachedToTargetServer(t,
		attachedToTargetEvent(rejectedSessionID, "page", "browser_context_id_0123456789"),
		300*time.Millisecond)

	ctx := context.Background()
	rejectAll := func(*target.EventAttachedToTarget) bool { return false }
	conn, err := NewConnection(ctx, wsURL, log.NewNullLogger(), rejectAll)
	require.NoError(t, err)
	t.Cleanup(conn.Close)

	action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	require.NoError(t, action.Do(ctx, conn))

	requireResumeThenDetach(t, received, rejectedSessionID)
}

// TestConnectionRejectedTargetClosedLocallyOnDetachError ensures a rejected
// target's session is closed locally even when the outgoing detach command
// itself errors (as it can against a real browser). Waiting for the
// browser's own Target.detachedFromTarget event to reap the session would
// leak it whenever that event never arrives.
func TestConnectionRejectedTargetClosedLocallyOnDetachError(t *testing.T) {
	t.Parallel()

	const rejectedSessionID = target.SessionID("session_id_0123456789")

	received := make(chan cdproto.Message, 16)
	handler := func(_ *websocket.Conn, msg *cdproto.Message, writeCh chan cdproto.Message, _ chan struct{}) {
		if msg.Method == "" {
			return
		}
		received <- *msg
		switch msg.Method {
		case cdproto.MethodType(cdproto.CommandTargetSetDiscoverTargets):
			writeCh <- cdproto.Message{
				Method: cdproto.EventTargetAttachedToTarget,
				Params: jsontext.Value(attachedToTargetEvent(rejectedSessionID, "page", "browser_context_id_0123456789")),
			}
			writeCh <- cdproto.Message{ID: msg.ID, Result: jsontext.Value([]byte("{}"))}
		case cdproto.MethodType(cdpruntime.CommandRunIfWaitingForDebugger):
			writeCh <- cdproto.Message{ID: msg.ID, SessionID: msg.SessionID, Result: jsontext.Value([]byte("{}"))}
		case cdproto.MethodType(target.CommandDetachFromTarget):
			// Simulate the browser rejecting the detach itself.
			writeCh <- cdproto.Message{ID: msg.ID, Error: &cdproto.Error{Message: "No session with given id"}}
		}
	}

	server := ws.NewServer(t, ws.WithCDPHandler("/cdp", handler, nil))
	u, err := url.Parse(server.ServerHTTP.URL)
	require.NoError(t, err)
	wsURL := fmt.Sprintf("ws://%s/cdp", u.Host)

	ctx := context.Background()
	rejectAll := func(*target.EventAttachedToTarget) bool { return false }
	conn, err := NewConnection(ctx, wsURL, log.NewNullLogger(), rejectAll)
	require.NoError(t, err)
	t.Cleanup(conn.Close)

	action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	require.NoError(t, action.Do(ctx, conn))

	require.Eventually(t, func() bool {
		return conn.getSession(rejectedSessionID) == nil
	}, 5*time.Second, 10*time.Millisecond,
		"session should be closed locally even though the detach command errored")
}

// newTestConnection dials a minimal fake CDP server that acknowledges
// every command with an empty success reply.
func newTestConnection(t *testing.T) *Connection {
	t.Helper()

	handler := func(_ *websocket.Conn, msg *cdproto.Message, writeCh chan cdproto.Message, _ chan struct{}) {
		writeCh <- cdproto.Message{ID: msg.ID, SessionID: msg.SessionID, Result: jsontext.Value([]byte("{}"))}
	}
	server := ws.NewServer(t, ws.WithCDPHandler("/cdp", handler, nil))
	u, err := url.Parse(server.ServerHTTP.URL)
	require.NoError(t, err)

	conn, err := NewConnection(context.Background(), fmt.Sprintf("ws://%s/cdp", u.Host), log.NewNullLogger(), nil)
	require.NoError(t, err)
	t.Cleanup(conn.Close)

	return conn
}

// TestConnectionDeliverToSessionAfterClose is a deterministic regression
// test for a race in recvLoop's dispatch to a session's readCh: getSession
// only holds the sessions lock for the map lookup, so a session obtained
// this way can already be closed - by closeSession, callable from any
// goroutine, not just recvLoop - by the time the dispatch actually runs.
// Without the <-session.done case, delivering to an already-closed
// session's readCh blocks forever: its readLoop has already exited, so
// there is no reader left, and neither c.closeCh nor c.done fire just
// because one session closed. That would stall recvLoop - the single
// goroutine reading every message for the whole connection - along with
// every other session sharing it.
//
// The session's readLoop is deliberately never started (done is closed by
// hand instead of via NewSession + closeSession), so there is provably no
// reader on readCh, ever - this removes any dependency on readLoop's own
// exit timing and drives the exact interleaving deterministically, rather
// than hoping to catch it.
func TestConnectionDeliverToSessionAfterClose(t *testing.T) {
	t.Parallel()

	const sid = target.SessionID("session_id_0123456789")
	const tid = target.ID("target_id_0123456789")

	conn := newTestConnection(t)

	session := &Session{
		BaseEventEmitter: NewBaseEventEmitter(context.Background()),
		conn:             conn,
		id:               sid,
		targetID:         tid,
		readCh:           make(chan *cdproto.Message),
		done:             make(chan struct{}),
		msgIDGen:         conn.msgIDGen,
		logger:           log.NewNullLogger(),
	}
	close(session.done) // no readLoop was ever started to close it itself

	done := make(chan bool, 1)
	go func() {
		done <- conn.deliverToSession(session, &cdproto.Message{Method: "Test.event", SessionID: sid})
	}()

	select {
	case stop := <-done:
		require.False(t, stop, "delivering to a closed session must not signal a connection-level stop")
	case <-time.After(2 * time.Second):
		t.Fatal("deliverToSession blocked forever delivering to an already-closed session")
	}
}

// TestConnectionCloseSessionConcurrent proves closeSession is safe to call
// concurrently, and repeatedly, for the same session - the exact shape of
// detachSession's own closeSession call racing the browser's genuine
// Target.detachedFromTarget event arriving and being handled by recvLoop's
// own closeSession call, or any other pair of callers. Under -race, a
// data race here would fail the test; closeSession's own locking must
// also make it safe to call twice - only the first caller may release the
// session, every other caller must see it already gone.
func TestConnectionCloseSessionConcurrent(t *testing.T) {
	t.Parallel()

	const sid = target.SessionID("session_id_0123456789")
	const tid = target.ID("target_id_0123456789")
	const callers = 50

	conn := newTestConnection(t)

	conn.sessionsMu.Lock()
	conn.sessions[sid] = NewSession(context.Background(), conn, sid, tid, log.NewNullLogger(), conn.msgIDGen)
	conn.sessionsMu.Unlock()

	var wg sync.WaitGroup
	results := make([]bool, callers)
	for i := range callers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = conn.closeSession(sid, tid)
		}(i)
	}
	wg.Wait()

	var released int
	for _, ok := range results {
		if ok {
			released++
		}
	}
	require.Equal(t, 1, released, "exactly one concurrent closeSession call should release the session")
	require.Nil(t, conn.getSession(sid), "the session must be gone from the connection after closing")
}

func TestConnectionCreateSession(t *testing.T) {
	t.Parallel()

	cmdsReceived := make([]cdproto.MethodType, 0)
	handler := func(conn *websocket.Conn, msg *cdproto.Message, writeCh chan cdproto.Message, done chan struct{}) {
		if msg.SessionID == "" && msg.Method != "" {
			switch msg.Method {
			case cdproto.MethodType(cdproto.CommandTargetSetDiscoverTargets):
				writeCh <- cdproto.Message{
					ID:        msg.ID,
					SessionID: msg.SessionID,
					Result:    jsontext.Value([]byte("{}")),
				}
			case cdproto.MethodType(cdproto.CommandTargetAttachToTarget):
				switch msg.Method {
				case cdproto.MethodType(cdproto.CommandTargetSetDiscoverTargets):
					writeCh <- cdproto.Message{
						ID:        msg.ID,
						SessionID: msg.SessionID,
						Result:    jsontext.Value([]byte("{}")),
					}
				case cdproto.MethodType(cdproto.CommandTargetAttachToTarget):
					writeCh <- cdproto.Message{
						Method: cdproto.EventTargetAttachedToTarget,
						Params: jsontext.Value([]byte(`
						{
							"sessionId": "0123456789",
							"targetInfo": {
								"targetId": "abcdef0123456789",
								"type": "page",
								"title": "",
								"url": "about:blank",
								"attached": true,
								"browserContextId": "0123456789876543210"
							},
							"waitingForDebugger": false
						}
						`)),
					}
					writeCh <- cdproto.Message{
						ID:        msg.ID,
						SessionID: msg.SessionID,
						Result:    jsontext.Value([]byte(`{"sessionId":"0123456789"}`)),
					}
				}
			}
		}
	}

	server := ws.NewServer(t, ws.WithCDPHandler("/cdp", handler, &cmdsReceived))

	t.Run("create session for target", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		url, _ := url.Parse(server.ServerHTTP.URL)
		wsURL := fmt.Sprintf("ws://%s/cdp", url.Host)
		conn, err := NewConnection(ctx, wsURL, log.NewNullLogger(), nil)

		if assert.NoError(t, err) {
			session, err := conn.createSession(&target.Info{
				TargetID:         "abcdef0123456789",
				Type:             "page",
				BrowserContextID: "0123456789876543210",
			})

			require.NoError(t, err)
			require.NotNil(t, session)
			require.NotEmpty(t, session.id)
			require.NotEmpty(t, conn.sessions)
			require.Len(t, conn.sessions, 1)
			require.Equal(t, conn.sessions[session.id], session)
			require.Equal(t, []cdproto.MethodType{
				cdproto.CommandTargetAttachToTarget,
			}, cmdsReceived)
		}
	})
}

// Connecting fails for two unrelated reasons that must not be confused: the
// browser was not reachable, or nothing was ever reached to begin with. Only
// the former says anything about a dependency being unavailable.
func TestNewConnectionMarksOnlyUnreachableEndpoints(t *testing.T) {
	t.Parallel()

	// Port 1 is refused rather than left hanging, and sits outside the range
	// the OS hands out, so nothing else in this binary can take it: a port
	// obtained by binding and closing again can be picked up by any other
	// listener before the dial, leaving this connecting to something.
	const refused = "ws://127.0.0.1:1/devtools/browser/unreachable"

	// A server that answers the handshake and never upgrades, as something
	// guarding the endpoint would.
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(unauthorized.Close)
	unauthorizedWS := "ws" + strings.TrimPrefix(unauthorized.URL, "http") + "/devtools/browser/guarded"

	tests := []struct {
		name            string
		wsURL           string
		wantUnreachable bool
	}{
		{
			name:            "connection refused",
			wsURL:           refused,
			wantUnreachable: true,
		},
		{
			// The browser answered the handshake, turning us away rather than
			// being absent, so this is not a browser that could not be reached.
			name:            "handshake refused with 401",
			wsURL:           unauthorizedWS,
			wantUnreachable: false,
		},
		{
			// The dialer rejects these before dialing, so nothing was reached.
			name:            "wrong scheme",
			wsURL:           "http://localhost:9222",
			wantUnreachable: false,
		},
		{
			// WebSocket URLs may not carry user info, and the dialer turns the
			// URL down rather than connecting to it.
			name:            "user info in the URL",
			wsURL:           "ws://user:pass@127.0.0.1:1/devtools/browser/unreachable",
			wantUnreachable: false,
		},
		{
			name:            "not a URL at all",
			wsURL:           "://nonsense",
			wantUnreachable: false,
		},
		{
			// An out-of-range port cannot name a destination, so the address is
			// rejected and nothing is contacted.
			name:            "port out of range",
			wsURL:           "ws://127.0.0.1:99999/devtools/browser/unreachable",
			wantUnreachable: false,
		},
		{
			// This one does reach out and fail, even though the endpoint looks
			// unusable: port zero is dialed and refused by the OS.
			name:            "port zero",
			wsURL:           "ws://127.0.0.1:0/devtools/browser/unreachable",
			wantUnreachable: true,
		},
		// A hostless ws:// URL is deliberately not here. The dialer sends it to
		// localhost on the default HTTP port, so what comes back depends on
		// whether anything is listening there and on how the platform refuses
		// it. TestMarkDialFailure covers the classification instead.
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conn, err := NewConnection(context.Background(), tt.wsURL, log.NewNullLogger(), nil)
			require.Error(t, err)
			require.Nil(t, conn)

			assert.Equal(t, tt.wantUnreachable, IsUnreachable(err))
		})
	}
}

// The classification itself, away from a real network: a dial can fail in ways
// that are awkward to provoke on every platform, and what matters is which of
// them mean the browser never answered.
func TestMarkDialFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		err             error
		response        *http.Response
		wantUnreachable bool
	}{
		{
			// Whatever the answer said, something answered.
			name:            "a handshake that was answered",
			err:             websocket.ErrBadHandshake,
			response:        &http.Response{StatusCode: http.StatusUnauthorized},
			wantUnreachable: false,
		},
		{
			name:            "nothing listening",
			err:             &net.OpError{Op: "dial", Err: errors.New("connection refused")},
			wantUnreachable: true,
		},
		{
			name:            "the handshake timed out",
			err:             context.DeadlineExceeded,
			wantUnreachable: true,
		},
		{
			// The connection was taken and then dropped before the handshake
			// finished, which is what a wedged browser looks like from here.
			name:            "dropped before the handshake finished",
			err:             io.ErrUnexpectedEOF,
			wantUnreachable: true,
		},
		{
			name:            "closed without answering",
			err:             io.EOF,
			wantUnreachable: true,
		},
		{
			// Wrapped, as the dialer hands these back in practice.
			name:            "dropped before the handshake, wrapped",
			err:             fmt.Errorf("reading handshake response: %w", io.ErrUnexpectedEOF),
			wantUnreachable: true,
		},
		{
			// The address names no destination, so nothing was contacted.
			name:            "an address that cannot be dialed",
			err:             &net.OpError{Op: "dial", Err: &net.AddrError{Err: "invalid port", Addr: "99999"}},
			wantUnreachable: false,
		},
		{
			// Turned down before the dial.
			name:            "a URL the dialer will not take",
			err:             errors.New("malformed ws or wss URL"),
			wantUnreachable: false,
		},
		{
			// k6 stopped it, so the browser never got the chance to answer.
			// The dialer reports this as a network error, so it has to be
			// recognised before that check.
			name:            "k6 cancelled the dial",
			err:             &net.OpError{Op: "dial", Err: context.Canceled},
			wantUnreachable: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := markDialFailure(tt.err, tt.response)

			assert.Equal(t, tt.wantUnreachable, IsUnreachable(got))
			assert.Equal(t, tt.err.Error(), got.Error(), "the message must not change")
		})
	}
}

// A dial k6 stopped itself says nothing about the browser, which never got the
// chance to answer. The dialer reports a cancelled dial as a network error, the
// same shape as nothing listening, so this is checked against a real cancelled
// dial rather than a hand-built error.
func TestNewConnectionDoesNotMarkADialItCancelled(t *testing.T) {
	t.Parallel()

	// Somewhere that would otherwise be refused, so a failure to recognise the
	// cancellation would show up as the browser being unavailable.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	conn, err := NewConnection(ctx, "ws://127.0.0.1:1/devtools/browser/x", log.NewNullLogger(), nil)

	require.Error(t, err)
	require.Nil(t, conn)
	require.ErrorIs(t, err, context.Canceled, "the dial must have been cancelled, not refused")
	assert.False(t, IsUnreachable(err),
		"k6 stopped the dial, so nothing is known about the browser; got %v", err)
}

// A browser whose process is alive but wedged takes the connection and then
// stops, so the handshake never completes. Nothing answered, however far the
// connection got, and this is the shape the failure takes in practice.
func TestNewConnectionMarksABrowserThatGoesQuietMidHandshake(t *testing.T) {
	t.Parallel()

	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			// Take the request, then go away without answering it.
			go func() {
				_, _ = c.Read(make([]byte, 4096))
				_ = c.Close()
			}()
		}
	}()

	wsURL := "ws://" + l.Addr().String() + "/devtools/browser/wedged"
	conn, err := NewConnection(context.Background(), wsURL, log.NewNullLogger(), nil)

	require.Error(t, err)
	require.Nil(t, conn)
	assert.True(t, IsUnreachable(err),
		"a browser that took the connection and never answered is unavailable; got %v", err)
}

// A browser that answers a command with an error is reachable: it answered. Only
// a failure to get any answer at all is the browser being unavailable.
func TestConnectionSendDoesNotMarkProtocolErrors(t *testing.T) {
	t.Parallel()

	server := ws.NewServer(t, ws.WithCDPHandler("/cdp",
		func(_ *websocket.Conn, msg *cdproto.Message, writeCh chan cdproto.Message, _ chan struct{}) {
			if msg.Method == "" {
				return
			}
			writeCh <- cdproto.Message{
				ID:        msg.ID,
				SessionID: msg.SessionID,
				Error:     &cdproto.Error{Code: -32000, Message: "Not allowed"},
			}
		}, nil))

	ctx := context.Background()
	u, err := url.Parse(server.ServerHTTP.URL)
	require.NoError(t, err)

	conn, err := NewConnection(ctx, fmt.Sprintf("ws://%s/cdp", u.Host), log.NewNullLogger(), nil)
	require.NoError(t, err)
	t.Cleanup(conn.Close)

	action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	err = action.Do(ctx, conn)

	require.Error(t, err)
	assert.False(t, IsUnreachable(err),
		"a browser that answers with an error is reachable; got %v", err)
}

// A reply we cannot decode came from a browser that answered, so it is not the
// browser being unavailable. The error channel carries both kinds, which is why
// the marking belongs at the producers rather than where it is consumed.
func TestConnectionSendDoesNotMarkDecodingFailures(t *testing.T) {
	t.Parallel()

	server := ws.NewServer(t, ws.WithCDPHandler("/cdp",
		func(conn *websocket.Conn, msg *cdproto.Message, _ chan cdproto.Message, _ chan struct{}) {
			if msg.Method == "" {
				return
			}
			// Answer with something that is not a CDP envelope at all. Written
			// straight to the connection, since the harness's write channel
			// only carries well-formed messages.
			_ = conn.WriteMessage(websocket.TextMessage, []byte("{"))
		}, nil))

	ctx := context.Background()
	u, err := url.Parse(server.ServerHTTP.URL)
	require.NoError(t, err)

	conn, err := NewConnection(ctx, fmt.Sprintf("ws://%s/cdp", u.Host), log.NewNullLogger(), nil)
	require.NoError(t, err)
	t.Cleanup(conn.Close)

	action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	err = action.Do(ctx, conn)

	require.Error(t, err)
	assert.False(t, IsUnreachable(err),
		"a reply that will not decode came from a browser that answered; got %v", err)
}

// A close frame stays a close frame once an error carrying it has been wrapped,
// so handleIOError has to unwrap before it reads the code: websocket's own
// IsCloseError asserts on the error's type and would miss it. Getting this
// wrong turns a browser shutting down cleanly into a communication error.
func TestConnectionHandleIOErrorUnwrapsCloseErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		reported bool // whether it is passed on as an unexpected closure
		wantCode int
	}{
		{
			name: "normal closure",
			err:  &websocket.CloseError{Code: websocket.CloseNormalClosure},
		},
		{
			name: "wrapped normal closure",
			err:  AsUnreachable(&websocket.CloseError{Code: websocket.CloseNormalClosure}),
		},
		{
			name: "wrapped going away",
			err:  fmt.Errorf("reading: %w", &websocket.CloseError{Code: websocket.CloseGoingAway}),
		},
		{
			name:     "wrapped abnormal closure",
			err:      AsUnreachable(&websocket.CloseError{Code: websocket.CloseAbnormalClosure}),
			reported: true,
			wantCode: websocket.CloseAbnormalClosure,
		},
		{
			name:     "not a close error",
			err:      AsUnreachable(errors.New("broken pipe")),
			reported: true,
			wantCode: websocket.CloseGoingAway,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conn := &Connection{
				logger:  log.NewNullLogger(),
				errorCh: make(chan error, 1),
				closeCh: make(chan int, 1),
				done:    make(chan struct{}),
				closing: make(chan struct{}),
			}

			conn.handleIOError(tt.err)

			if !tt.reported {
				assert.Empty(t, conn.errorCh, "a clean close must not be reported as an error")
				assert.Empty(t, conn.closeCh, "a clean close must not end the connection itself")

				return
			}

			require.Len(t, conn.errorCh, 1, "an unexpected closure must be reported")
			assert.ErrorIs(t, <-conn.errorCh, tt.err)
			require.Len(t, conn.closeCh, 1, "an unexpected closure must end the connection")
			assert.Equal(t, tt.wantCode, <-conn.closeCh)
		})
	}
}

// sendRawFrameOnReply answers the first command with bytes written straight onto
// the socket, under the WebSocket library rather than through it, so that a test
// can hand the client a frame the library would never produce. It drops the
// connection afterwards, since whatever it sent leaves the stream unusable.
func sendRawFrameOnReply(t *testing.T, path string, frame []byte) *ws.Server {
	t.Helper()

	return ws.NewServer(t, ws.WithCDPHandler(path,
		func(conn *websocket.Conn, msg *cdproto.Message, _ chan cdproto.Message, _ chan struct{}) {
			if msg.Method == "" {
				return
			}
			_, _ = conn.UnderlyingConn().Write(frame)
			_ = conn.UnderlyingConn().Close()
		}, nil))
}

// dialTestServer connects to a test server and closes the connection when the
// test ends: ws.Server.Close leaves upgraded sockets alone, so the read and
// write loops would outlive the test otherwise.
func dialTestServer(t *testing.T, ctx context.Context, server *ws.Server, path string) *Connection {
	t.Helper()

	u, err := url.Parse(server.ServerHTTP.URL)
	require.NoError(t, err)

	conn, err := NewConnection(ctx, fmt.Sprintf("ws://%s%s", u.Host, path), log.NewNullLogger(), nil)
	require.NoError(t, err)
	t.Cleanup(conn.Close)

	return conn
}

// A browser that starts a reply and then disappears never answered, however far
// into the frame it got. The frame header arrives and promises more bytes than
// the browser goes on to send, so this surfaces as the decode of a reply that
// never arrived in full rather than as the frame read ending.
func TestConnectionSendMarksBrowserVanishingMidFrame(t *testing.T) {
	t.Parallel()

	// A final text frame announcing 100 bytes, followed by 10 of them. Frames
	// from a server are unmasked, so the length is the whole second byte.
	frame := append([]byte{0x81, 100}, []byte(`{"id":1,"`)...)

	ctx := context.Background()
	conn := dialTestServer(t, ctx, sendRawFrameOnReply(t, "/cdp", frame), "/cdp")

	action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	err := action.Do(ctx, conn)

	require.Error(t, err)
	assert.True(t, IsUnreachable(err),
		"a browser that vanished mid-reply never answered; got %v", err)
}

// A browser that breaks the WebSocket protocol is still a browser that answered.
// The library rejects the frame before any of it is handed over, which is a
// different failure from the socket going quiet, and must stay classified as one.
func TestConnectionSendDoesNotMarkMalformedFrames(t *testing.T) {
	t.Parallel()

	// A text frame with a reserved bit set, which no compression was negotiated
	// for. The library reads the header, rejects it, and reports a protocol
	// error rather than a closure.
	frame := []byte{0xC1, 2, '{', '}'}

	ctx := context.Background()
	conn := dialTestServer(t, ctx, sendRawFrameOnReply(t, "/cdp", frame), "/cdp")

	action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	err := action.Do(ctx, conn)

	require.Error(t, err)
	assert.False(t, IsUnreachable(err),
		"a browser that sent a malformed frame answered; got %v", err)
}

// The classification has to survive the handshake: a browser that goes away once
// the socket is up is as unavailable as one that never took the connection, and
// the marks that say so live in send and close rather than in the dial.
func TestConnectionSendMarksBrowserLostAfterConnecting(t *testing.T) {
	t.Parallel()

	server := ws.NewServer(t, ws.WithClosureAbnormalHandler("/closure-abnormal"))

	ctx := context.Background()
	conn := dialTestServer(t, ctx, server, "/closure-abnormal")

	action := newCommand(target.SetDiscoverTargets, target.SetDiscoverTargetsParams{Discover: true})
	err := action.Do(ctx, conn)

	require.Error(t, err)
	assert.True(t, IsUnreachable(err),
		"a browser that closed abnormally stopped answering; got %v", err)
}
