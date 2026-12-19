package log

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	collector "go.opentelemetry.io/proto/slim/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/slim/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

func findAttr(attrs []*commonpb.KeyValue, key string) (string, bool) {
	for _, a := range attrs {
		if a.GetKey() == key {
			return a.GetValue().GetStringValue(), true
		}
	}
	return "", false
}

func TestOtelLogOutput(t *testing.T) {
	t.Parallel()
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

func TestOtelEndpointPath(t *testing.T) {
	t.Parallel()
	for suffix, want := range map[string]string{
		"":              "/v1/logs",
		"/":             "/v1/logs",
		"/otlp":         "/otlp/v1/logs",
		"/otlp/":        "/otlp/v1/logs",
		"/otlp/v1/logs": "/otlp/v1/logs",
	} {
		t.Run("suffix="+suffix, func(t *testing.T) {
			t.Parallel()
			paths := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths <- r.URL.Path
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

func TestOtelConfigFromEnv(t *testing.T) {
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

func TestOtelProtocolEnv(t *testing.T) {
	t.Parallel()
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
			t.Parallel()
			env := map[string]string{
				"OTEL_EXPORTER_OTLP_PROTOCOL":      tc.generic,
				"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL": tc.logs,
			}
			_, err := OtelFromConfigLine(logrus.New(), tc.line, env)
			if tc.wantErr {
				assert.ErrorContains(t, err, "is not supported by the otel log output")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestOtelExportError(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)

	t.Run("logs to fallback", func(t *testing.T) {
		t.Parallel()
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
		t.Parallel()
		logger := logrus.New()
		logger.SetOutput(io.Discard)

		hook, err := OtelFromConfigLine(nil, "otel="+server.URL, nil)
		require.NoError(t, err)
		logger.AddHook(hook)
		logger.Info("will fail without fallback")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		hook.Listen(ctx)
	})
}

func TestOtelDroppedRecords(t *testing.T) {
	t.Parallel()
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
	for _, line := range []string{
		"otel=",
		"level=warn",
		"otel=ftp://localhost",
		"otel=https://",
		"otel=http://user:pass@localhost",
		"otel=http://localhost?a=1",
		"otel=http://localhost#frag",
		"otel=http://localhost,level=invalid",
		"otel=http://localhost,unknown=value",
		"otel=http://localhost,header.=bad",
		"otel=http://localhost,header.Bad Header=bad",
		"otel=http://localhost,header.Bad:Name=bad",
		"otel=http://localhost,header.X-Bad=a\r\nb",
		"otel=http://localhost,header.X-Bad=a\x00b",
		"otel=,level=invalid",
	} {
		_, err := OtelFromConfigLine(logrus.New(), line, nil)
		assert.Error(t, err, line)
	}
}
