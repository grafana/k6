package log

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	collector "go.opentelemetry.io/proto/slim/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/slim/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"go.k6.io/k6/v2/internal/lib/testutils"
)

func findAttr(attrs []*commonpb.KeyValue, key string) (string, bool) {
	for _, a := range attrs {
		if a.GetKey() == key {
			return a.GetValue().GetStringValue(), true
		}
	}
	return "", false
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelLogOutput(t *testing.T) {
	testutils.ClearOtelEnv(t)
	requests := make(chan *collector.ExportLogsServiceRequest, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/otlp/v1/logs", r.URL.Path)
		assert.Equal(t, "Basic abc=", r.Header.Get("Authorization"))

		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)

		req := new(collector.ExportLogsServiceRequest)
		assert.NoError(t, proto.Unmarshal(body, req))

		requests <- req
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	hook, err := OtelFromConfigLine(logger, "otel="+server.URL+
		"/otlp/v1/logs,header.authorization=Basic old=,header.Authorization=Basic abc=,level=warn", nil)
	require.NoError(t, err)
	logger.AddHook(hook)
	logger.Info("filtered")
	logger.WithField("source", "console").Warn("last message")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	hook.Listen(ctx)
	require.Len(t, requests, 1)

	batch := (<-requests).GetResourceLogs()
	require.Len(t, batch, 1)
	serviceName, ok := findAttr(batch[0].GetResource().GetAttributes(), "service.name")
	require.True(t, ok)
	assert.Equal(t, "k6", serviceName)

	scopes := batch[0].GetScopeLogs()
	require.Len(t, scopes, 1)

	records := scopes[0].GetLogRecords()
	require.Len(t, records, 1)

	record := records[0]
	assert.Equal(t, "last message", record.GetBody().GetStringValue())
	assert.Equal(t, "SEVERITY_NUMBER_WARN", record.GetSeverityNumber().String())
	require.Len(t, record.GetAttributes(), 1)
	assert.Equal(t, "source", record.Attributes[0].Key)
	assert.Equal(t, "console", record.Attributes[0].Value.GetStringValue())
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelEndpointPath(t *testing.T) {
	testutils.ClearOtelEnv(t)
	for suffix, want := range map[string]string{
		"":                "/v1/logs",
		"/":               "/v1/logs",
		"/otlp":           "/otlp/v1/logs",
		"/otlp/":          "/otlp/v1/logs",
		"/otlp/v1/logs":   "/otlp/v1/logs",
		"/a%2Fb":          "/a%2Fb/v1/logs",
		"/a%2Fb/":         "/a%2Fb/v1/logs",
		"/a%2Fb/v1/logs":  "/a%2Fb/v1/logs",
		"/a%2Fb/v1/logs/": "/a%2Fb/v1/logs",
	} {
		t.Run("suffix="+suffix, func(t *testing.T) {
			paths := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths <- r.URL.EscapedPath()
				w.Header().Set("Content-Type", "application/x-protobuf")
			}))
			defer server.Close()

			logger := logrus.New()
			logger.SetOutput(io.Discard)

			hook, err := OtelFromConfigLine(logger, "otel="+server.URL+suffix, nil)
			require.NoError(t, err)
			logger.AddHook(hook)
			logger.Info("hello")

			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			hook.Listen(ctx)

			require.Len(t, paths, 1)
			assert.Equal(t, want, <-paths)
		})
	}
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelTypedNilError(t *testing.T) {
	testutils.ClearOtelEnv(t)
	requests := make(chan *collector.ExportLogsServiceRequest, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)

		req := new(collector.ExportLogsServiceRequest)
		assert.NoError(t, proto.Unmarshal(body, req))

		requests <- req
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	hook, err := OtelFromConfigLine(logger, "otel="+server.URL, nil)
	require.NoError(t, err)
	logger.AddHook(hook)

	// (*url.Error)(nil).Error() dereferences its receiver and panics if not normalized.
	var typedNil *url.Error
	require.NotPanics(t, func() {
		logger.WithError(typedNil).WithField("cause", typedNil).Info("typed nil errors")
	})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	hook.Listen(ctx)

	require.Len(t, requests, 1)
	records := (<-requests).GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()
	require.Len(t, records, 1)
	assert.Equal(t, "typed nil errors", records[0].GetBody().GetStringValue())
}

func TestOtelConfigFromEnv(t *testing.T) {
	testutils.ClearOtelEnv(t)
	for _, line := range []string{"otel", "otel=,header.X-Test=yes,level=info"} {
		t.Run(line, func(t *testing.T) {
			requests := make(chan *collector.ExportLogsServiceRequest, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/custom/logs", r.URL.Path)
				if line != "otel" {
					assert.Equal(t, "yes", r.Header.Get("X-Test"))
				}

				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)

				req := new(collector.ExportLogsServiceRequest)
				assert.NoError(t, proto.Unmarshal(body, req))

				requests <- req
				w.Header().Set("Content-Type", "application/x-protobuf")
			}))
			defer server.Close()

			t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", server.URL+"/custom/logs")
			t.Setenv("OTEL_SERVICE_NAME", "custom-k6")

			logger := logrus.New()
			logger.SetOutput(io.Discard)

			hook, err := OtelFromConfigLine(logger, line, nil)
			require.NoError(t, err)
			logger.AddHook(hook)
			logger.Info("from env")

			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			hook.Listen(ctx)
			require.Len(t, requests, 1)

			batch := (<-requests).GetResourceLogs()
			require.Len(t, batch, 1)
			serviceName, ok := findAttr(batch[0].GetResource().GetAttributes(), "service.name")
			require.True(t, ok)
			assert.Equal(t, "custom-k6", serviceName)
		})
	}
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelProtocolEnv(t *testing.T) {
	testutils.ClearOtelEnv(t)
	cases := []struct {
		name, generic, logs, line string
		wantErr                   bool
	}{
		{name: "grpc", generic: "grpc", line: "otel", wantErr: true},
		{name: "http/json", logs: "http/json", line: "otel=,level=info", wantErr: true},
		{name: "http/protobuf", generic: "http/protobuf", line: "otel"},
		{name: "logs overrides generic", generic: "grpc", logs: "http/protobuf", line: "otel"},
		{name: "explicit URL ignores env", generic: "grpc", line: "otel=http://localhost:4318"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				"OTEL_EXPORTER_OTLP_PROTOCOL":      tc.generic,
				"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL": tc.logs,
			}
			hook, err := OtelFromConfigLine(logrus.New(), tc.line, env)
			if tc.wantErr {
				assert.ErrorContains(t, err, "is not supported by the otel log output")
				return
			}
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			hook.Listen(ctx)
		})
	}
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelExportError(t *testing.T) {
	testutils.ClearOtelEnv(t)

	t.Run("logs to fallback", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer server.Close()

		fallback, fallbackHook := test.NewNullLogger()
		logger := logrus.New()
		logger.SetOutput(io.Discard)

		hook, err := OtelFromConfigLine(fallback, "otel="+server.URL, nil)
		require.NoError(t, err)
		logger.AddHook(hook)
		logger.Info("will fail")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		hook.Listen(ctx)

		require.NotEmpty(t, fallbackHook.Entries)
		assert.Equal(t, logrus.WarnLevel, fallbackHook.LastEntry().Level)
		assert.Equal(t, "Failed to export OpenTelemetry logs", fallbackHook.LastEntry().Message)
	})

	t.Run("nil fallback", func(t *testing.T) {
		received := make(chan struct{}, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			select {
			case received <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer server.Close()

		logger := logrus.New()
		logger.SetOutput(io.Discard)

		hook, err := OtelFromConfigLine(nil, "otel="+server.URL, nil)
		require.NoError(t, err)
		logger.AddHook(hook)
		logger.Info("will fail without fallback")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		hook.Listen(ctx)

		assert.Len(t, received, 1)
	})
}

type stubLogExporter struct {
	exportFn   func(context.Context, []sdklog.Record) error
	shutdownFn func(context.Context) error
}

func (s stubLogExporter) Export(ctx context.Context, records []sdklog.Record) error {
	if s.exportFn != nil {
		return s.exportFn(ctx, records)
	}
	return nil
}

func (s stubLogExporter) Shutdown(ctx context.Context) error {
	if s.shutdownFn != nil {
		return s.shutdownFn(ctx)
	}
	return nil
}

func (s stubLogExporter) ForceFlush(context.Context) error {
	return nil
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelShutdownError(t *testing.T) {
	testutils.ClearOtelEnv(t)

	t.Run("exporter shutdown error", func(t *testing.T) {
		fallback, fallbackHook := test.NewNullLogger()
		logger := logrus.New()
		logger.SetOutput(io.Discard)

		hook := newOtelHook(resource.Empty(), stubLogExporter{
			shutdownFn: func(context.Context) error {
				return errors.New("shutdown failed")
			},
		}, fallback, logrus.AllLevels)
		logger.AddHook(hook)
		logger.Info("hello")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		hook.Listen(ctx)

		require.NotEmpty(t, fallbackHook.Entries)
		assert.Equal(t, logrus.WarnLevel, fallbackHook.LastEntry().Level)
		assert.Equal(t, "Failed to flush OpenTelemetry logs", fallbackHook.LastEntry().Message)
	})

	t.Run("in-flight batch timed out at shutdown", func(t *testing.T) {
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })

		fallback, fallbackHook := test.NewNullLogger()
		logger := logrus.New()
		logger.SetOutput(io.Discard)

		hook := newOtelHook(resource.Empty(), stubLogExporter{
			exportFn: func(_ context.Context, _ []sdklog.Record) error {
				<-release
				return nil
			},
		}, fallback, logrus.AllLevels)
		hook.flushTimeout = 50 * time.Millisecond
		logger.AddHook(hook)
		logger.Info("in-flight message")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		hook.Listen(ctx)

		require.Len(t, fallbackHook.Entries, 2)
		assert.Equal(t, logrus.WarnLevel, fallbackHook.Entries[0].Level)
		assert.Equal(t, "Failed to flush OpenTelemetry logs", fallbackHook.Entries[0].Message)
		assert.Equal(t, logrus.WarnLevel, fallbackHook.Entries[1].Level)
		assert.Contains(t, fallbackHook.Entries[1].Message, "k6 dropped 1 log messages")
	})
}

func TestOtelExportCountsReceived(t *testing.T) {
	t.Parallel()

	received := new(atomic.Uint64)
	exporter := fallbackExporter{
		Exporter: stubLogExporter{exportFn: func(ctx context.Context, _ []sdklog.Record) error {
			return ctx.Err()
		}},
		received: received,
	}
	ctx, cancel := context.WithCancel(t.Context())

	require.NoError(t, exporter.Export(ctx, make([]sdklog.Record, 2)))
	assert.Equal(t, uint64(2), received.Load())

	cancel()
	require.NoError(t, exporter.Export(ctx, make([]sdklog.Record, 3)))
	assert.Equal(t, uint64(2), received.Load(), "records cut off by the deadline must not count as received")
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelDroppedRecords(t *testing.T) {
	testutils.ClearOtelEnv(t)

	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()

	fallback, fallbackHook := test.NewNullLogger()
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	hook, err := OtelFromConfigLine(fallback, "otel="+server.URL, nil)
	require.NoError(t, err)
	logger.AddHook(hook)
	// The first batch blocks in the server, so the rest overflows the 2048-record queue.
	for range 5000 {
		logger.Info("flood")
	}
	close(release)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	hook.Listen(ctx)

	require.NotNil(t, fallbackHook.LastEntry())
	assert.Equal(t, logrus.WarnLevel, fallbackHook.LastEntry().Level)
	assert.Contains(t, fallbackHook.LastEntry().Message, "log messages that weren't sent to OpenTelemetry")
}

func TestOtelInvalidConfig(t *testing.T) {
	t.Parallel()
	cases := []struct {
		line    string
		wantErr string
	}{
		{"otel=", "invalid otel log configuration:"},
		{"level=warn", "invalid otel log configuration"},
		{"otel=ftp://localhost", "expected an HTTP or HTTPS log endpoint"},
		{"otel=https://", "expected an HTTP or HTTPS log endpoint"},
		{"otel=http://user:pass@localhost", "expected an HTTP or HTTPS log endpoint"},
		{"otel=http://localhost?a=1", "expected an HTTP or HTTPS log endpoint"},
		{"otel=http://localhost#frag", "expected an HTTP or HTTPS log endpoint"},
		{"otel=http://localhost,level=invalid", "unknown log level invalid"},
		{"otel=http://localhost,unknown=value", `unknown otel log config key "unknown"`},
		{"otel=http://localhost,header.=bad", `unknown otel log config key "header."`},
		{"otel=http://localhost,header.Bad Header=bad", `invalid otel log header name "Bad Header"`},
		{"otel=http://localhost,header.Bad:Name=bad", `invalid otel log header name "Bad:Name"`},
		{"otel=http://localhost,header.X-Bad=a\r\nb", `invalid value for otel log header "X-Bad"`},
		{"otel=http://localhost,header.X-Bad=a\x00b", `invalid value for otel log header "X-Bad"`},
		{"otel=,level=invalid", "unknown log level invalid"},
	}
	for _, tc := range cases {
		_, err := OtelFromConfigLine(logrus.New(), tc.line, nil)
		assert.ErrorContains(t, err, tc.wantErr, tc.line)
	}
}

func TestTruncateLogMessage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		msg           string
		maxSize       int
		want          string
		wantTruncated bool
	}{
		{
			name:    "below limit",
			msg:     "hello",
			maxSize: 10,
			want:    "hello",
		},
		{
			name:    "exact ASCII boundary",
			msg:     "123456",
			maxSize: 6,
			want:    "123456",
		},
		{
			name:          "one over ASCII boundary",
			msg:           "1234567",
			maxSize:       6,
			want:          "123... omitting 1 characters ...567",
			wantTruncated: true,
		},
		{
			name:    "unicode exact rune boundary with byte length over limit",
			msg:     "🎉🔥🚀✨",
			maxSize: 4,
			want:    "🎉🔥🚀✨",
		},
		{
			name:          "unicode emoji over limit preserves valid UTF-8",
			msg:           "🎉🔥🚀✨🌟",
			maxSize:       4,
			want:          "🎉🔥... omitting 1 characters ...✨🌟",
			wantTruncated: true,
		},
		{
			name:    "1MB limit boundary unchanged",
			msg:     strings.Repeat("a", otelMsgMaxSize),
			maxSize: otelMsgMaxSize,
			want:    strings.Repeat("a", otelMsgMaxSize),
		},
		{
			name:          "1MB limit exceeded by one",
			msg:           "H" + strings.Repeat("x", otelMsgMaxSize-1) + "T",
			maxSize:       otelMsgMaxSize,
			want:          "H" + strings.Repeat("x", otelMsgMaxSize/2-1) + "... omitting 1 characters ..." + strings.Repeat("x", otelMsgMaxSize/2-1) + "T",
			wantTruncated: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, truncated := truncateLogMessage(tc.msg, tc.maxSize)
			assert.Equal(t, tc.wantTruncated, truncated)
			assert.Equal(t, tc.want, got)
			assert.True(t, utf8.ValidString(got))
		})
	}
}

//nolint:paralleltest // clears OTEL_* env vars via t.Setenv
func TestOtelMsgTruncationAndPreservation(t *testing.T) {
	testutils.ClearOtelEnv(t)

	requests := make(chan *collector.ExportLogsServiceRequest, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)

		req := new(collector.ExportLogsServiceRequest)
		assert.NoError(t, proto.Unmarshal(body, req))

		requests <- req
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()

	var outBuf bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&outBuf)

	otelHook, err := OtelFromConfigLine(logger, "otel="+server.URL, nil)
	require.NoError(t, err)
	otherHook := test.NewLocal(logger)
	// Register otelHook before otherHook so any accidental mutation of entry would leak to otherHook.
	logger.Hooks = make(logrus.LevelHooks)
	logger.AddHook(otelHook)
	logger.AddHook(otherHook)

	fullMsg := "HEAD" + strings.Repeat("x", otelMsgMaxSize) + "TAIL" // otelMsgMaxSize + 8 runes
	var typedNil *url.Error
	require.NotPanics(t, func() {
		logger.WithError(typedNil).WithField("source", "console").Info(fullMsg)
	})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	otelHook.Listen(ctx)

	require.Len(t, requests, 1)
	records := (<-requests).GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()
	require.Len(t, records, 1)

	gotBody := records[0].GetBody().GetStringValue()
	assert.True(t, strings.HasPrefix(gotBody, "HEAD"))
	assert.True(t, strings.HasSuffix(gotBody, "TAIL"))
	assert.Contains(t, gotBody, "... omitting 8 characters ...")
	source, ok := findAttr(records[0].GetAttributes(), "source")
	require.True(t, ok)
	assert.Equal(t, "console", source)

	// Other hooks and logger output must still observe the original unmodified entry.
	require.Len(t, otherHook.Entries, 1)
	assert.Equal(t, fullMsg, otherHook.Entries[0].Message)
	assert.Equal(t, "console", otherHook.Entries[0].Data["source"])
	assert.Equal(t, typedNil, otherHook.Entries[0].Data[logrus.ErrorKey])
	assert.Contains(t, outBuf.String(), fullMsg)
}
