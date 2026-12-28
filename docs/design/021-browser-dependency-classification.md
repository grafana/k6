# Which browser failures count as an unavailable dependency

|               |                                                                        |
| :------------ | :--------------------------------------------------------------------- |
| **author**    | @rafa-munoz                                                             |
| **status**    | 📖 reference — describes current behaviour                              |
| **references** | [#6768](https://github.com/grafana/k6/issues/6768) [#6770](https://github.com/grafana/k6/pull/6770) [#6782](https://github.com/grafana/k6/pull/6782) |

## Why this exists

When k6 cannot use a remote browser it aborts the run, because every later
iteration would fail the same way. How it aborts decides what users are told:

- `AbortedByDependency`, exit **111** — something k6 depends on was not
  available. Nobody's script did this.
- `AbortedByScriptAbort`, exit **108** — reported as though the script called
  `execution.test.abort()`, which sends users looking for code that does not
  exist.

The rule has twice been written too broadly and twice too narrowly, because it
lived only in prose and each review found a new edge. This page is the list, so
a new edge adds a row and a test rather than a rewrite of the rule.

**The rule:** a failure is marked unavailable only when k6 reached out to the
browser and got nothing back. If the browser answered in any way, or the failure
was on k6's side, it stays unmarked. Anything not listed here stays unmarked.

## Dialing the DevTools WebSocket

Classified by `markDialFailure` in
`internal/js/modules/k6/browser/common/connection.go`.

| Failure | Exit | Why |
|---|---|---|
| Nothing listening, host or network unreachable (`*net.OpError`) | 111 | Nothing answered. |
| Dial or handshake timed out (`context.DeadlineExceeded`) | 111 | Reached out, nothing came back in time. |
| Connection taken, then closed before the handshake finished (`io.EOF`, `io.ErrUnexpectedEOF`) | 111 | The browser process is alive but wedged. This is the shape the original incident took. |
| Handshake answered with an HTTP status, such as 401 or 404 (`response != nil`) | 108 | The browser, or something in front of it, answered and turned k6 away. |
| TLS certificate rejected during the handshake | 108 | The peer answered; this is a TLS configuration problem. |
| URL carrying user info, or an address that cannot name a destination (`*net.AddrError`) | 108 | Rejected before any dial, so nothing was contacted. |
| DNS lookup failed (`*net.DNSError`) | 111 | **See open question 1.** |
| k6 cancelled the dial itself (`context.Canceled`) | 108 | k6 stopped it, so the browser never got the chance to answer. |

## After the socket is open

Classified by `markIfTransport`, and by the marks in `close`, `send` and
`sendLoop`, in the same file.

| Failure | Exit | Why |
|---|---|---|
| The connection dropped mid-read or mid-write (a `net.Error` from the socket) | 111 | The browser vanished. |
| The socket closed without a close frame (1006, abnormal closure) | 111 | The browser went away without saying so. |
| A malformed WebSocket frame | 108 | The browser answered, badly. The library reports these as plain errors, not closures. |
| A reply that will not parse, in syntax or in shape | 108 | The browser answered, badly. |
| k6's own encoding failed, or a write after k6 closed (`ErrCloseSent`) | 108 | It failed on k6's side. |
| k6's context was cancelled (`ContextErr`) | 108 | k6 stopped it; nothing is known about the browser. |
| The browser closed with a code, such as 1000, 1008 or 1011 | 111 | **See open question 2.** |
| A command got no reply before its deadline | 108 or 111 | **See open question 3.** |

## After the browser is connected

| Failure | Exit | Why |
|---|---|---|
| Local setup, such as `NewBrowserContext` or `setDownloadsPath` | 108 | The browser is reachable; the failure is k6's. |

## Open questions

These rows record what the code does today. Each carries a recommendation for
what it should do instead, and the case against it, so the decision is visible
rather than buried. They are recommendations and not changes because each one
alters behaviour users may depend on, and that is a call for the browser
maintainers.

A fourth, a dial k6 cancelled itself being reported as an unavailable browser,
was a plain bug rather than a decision, and is fixed.

1. **DNS failure is marked 111. It should be 108.** The hostname comes from the
   user's own configuration, so a name that does not resolve means nothing was
   contacted and nothing is known about whether a browser exists — the same
   situation as a malformed URL, which is already 108. It is 111 today only
   because Go wraps `*net.DNSError` inside `*net.OpError`, so the same check
   catches it as a refused connection. That is an accident of error wrapping,
   not a decision anyone made.

   The counter-argument, which is narrower but real: in a pool the hostname
   comes from service discovery rather than from a person, so a name that stops
   resolving does mean the dependency went away.

2. **Any close code is marked 111. Only an abnormal closure should be.** A
   browser that closes with 1008 or 1011 answered and chose to close, which is
   not the same as one that never answered. A clean 1000 or 1001 is handled
   before anything propagates, so its mark is discarded and the run is
   unaffected; 1008 and 1011 do reach the user as 111.

   This is the riskiest of the three to change, because the marking it would
   narrow is on the path every running test uses, not only on connecting.

3. **A timeout is classified by whichever path notices it first. It should be
   111, and the cancelled case should be split out.** Caught in `send`'s context
   case it becomes `ContextErr` and stays unmarked (108); passed to
   `markIfTransport` it is marked (111), because `context.DeadlineExceeded`
   satisfies `net.Error` through its `Timeout` method. A browser that accepted
   the connection and then stopped answering is the wedged case, which is 111
   everywhere else, so that is the answer the split should land on.

   The reason it cannot simply be marked is that `ContextErr` also fires when k6
   cancels the context itself, on shutdown, and that must stay 108. The fix is
   to tell a deadline from a cancellation there, as `markDialFailure` now does
   for the dial.

   Both paths are verified against the classifier; which one a given timeout
   takes has not been measured end to end, and may be a race.

## Keeping this true

Every row above was checked against a built binary or against the classifier
directly. Rows in the first table have a case in `TestMarkDialFailure` or
`TestNewConnectionMarksOnlyUnreachableEndpoints`; the end-to-end exit codes are
pinned by `TestBrowserRemoteEndpointExitCodes` in `internal/cmd/tests`.

Of the seven places that mark an error, only two are reachable from a test: the
dial and `markIfTransport`. Removing any of the other five — in `close`, two in
`send`, two in `sendLoop` — leaves every test passing, because the read loop
notices the failure first and marks it before they are reached. Those five are
defensive and unproven.

A new edge case should arrive as a new row here and a new case in those tables.
