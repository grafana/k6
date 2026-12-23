package grpc_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.k6.io/k6/v2/internal/lib/testutils/grpcservice"
)

// runStreamWithTail runs a server-streaming call that ends server-side (either
// a clean end or an error), and whose 'end'/'error' handler runs tail
// (stream.end() or a stream.write()) and then records that it returned.
// Before the fix, tail parked the VU goroutine on writeQueueCh forever.
//
// Note: on the unfixed code the parked event-loop goroutine leaks past the
// watchdog below; it is blocked in the send and touches nothing afterwards.
func runStreamWithTail(t *testing.T, serverError bool, tail, dropLog string) {
	t.Helper()

	ts := newTestState(t)
	// the drop log is Debug-level; the harness logger defaults to Info
	ts.logger.(*logrus.Logger).SetLevel(logrus.DebugLevel)

	stub := &featureExplorerStub{}
	if serverError {
		stub.listFeatures = func(*grpcservice.Rectangle, grpcservice.FeatureExplorer_ListFeaturesServer) error {
			return status.Error(codes.NotFound, "boom")
		}
	} else {
		stub.listFeatures = func(_ *grpcservice.Rectangle, stream grpcservice.FeatureExplorer_ListFeaturesServer) error {
			return stream.Send(&grpcservice.Feature{Name: "foo"})
		}
	}
	grpcservice.RegisterFeatureExplorerServer(ts.httpBin.ServerGRPC, stub)

	var handler string
	if serverError {
		handler = `
		stream.on('error', function (e) {
			call('Error called');
			` + tail + `
			call('returned');
		});`
	} else {
		handler = `
		stream.on('data', function (data) {
			call('Feature:' + data.name);
		});
		stream.on('end', function () {
			call('End called');
			` + tail + `
			call('returned');
		});`
	}

	initString := codeBlock{
		code: `
		var client = new grpc.Client();
		client.load([], "../../../../lib/testutils/grpcservice/route_guide.proto");`,
	}
	vuString := codeBlock{
		code: `
		client.connect("GRPCBIN_ADDR");
		let stream = new grpc.Stream(client, "main.FeatureExplorer/ListFeatures")
		` + handler + `
		// only the request message, no stream.end() here
		stream.write({
			lo: {
			  latitude: 1,
			  longitude: 2,
			},
			hi: {
			  latitude: 3,
			  longitude: 4,
			},
		});`,
	}

	_, err := ts.Run(initString.code)
	require.NoError(t, err)

	ts.ToVUContext()

	done := make(chan error, 1)
	go func() {
		_, err := ts.RunOnEventLoop(vuString.code)
		done <- err
	}()

	select {
	case err := <-done:
		require.NoError(t, err, "script returned")
	case <-time.After(5 * time.Second):
		t.Fatalf("script parked forever after the server closed the stream: %s", tail)
	}

	// The dropped message must leave a debug-level trace, so the behavior is
	// observable in tests rather than silently rotting.
	foundDrop := false
	for _, entry := range ts.loggerHook.Drain() {
		if strings.Contains(entry.Message, dropLog) {
			foundDrop = true
			break
		}
	}
	require.True(t, foundDrop, "expected a debug log %q when the message is dropped", dropLog)
}

func TestStream_EndAfterServerClosed(t *testing.T) {
	t.Parallel()
	runStreamWithTail(t, false, `stream.end();`, "stream is already closed, nothing to close")
}

func TestStream_WriteAfterServerClosed(t *testing.T) {
	t.Parallel()
	runStreamWithTail(t, false, `stream.write({lo: {latitude: 1, longitude: 2}, hi: {latitude: 1, longitude: 2}});`, "stream is already closed, dropping the message")
}

func TestStream_EndAfterServerError(t *testing.T) {
	t.Parallel()
	runStreamWithTail(t, true, `stream.end();`, "stream is already closed, nothing to close")
}

func TestStream_WriteAfterServerError(t *testing.T) {
	t.Parallel()
	runStreamWithTail(t, true, `stream.write({lo: {latitude: 1, longitude: 2}, hi: {latitude: 1, longitude: 2}});`, "stream is already closed, dropping the message")
}
