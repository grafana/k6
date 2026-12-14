package log

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/contrib/bridges/otellogrus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	"golang.org/x/net/http/httpguts"

	"go.k6.io/k6/v2/internal/lib/strvals"
)

const otelLogsPath = "/v1/logs"

// fallbackExporter logs export errors to the fallback logger instead of returning them to the
// BatchProcessor, which would otherwise pass them to otel.Handle -> stdlog -> the primary logger
// and cause an export-error feedback loop. It also counts the records it receives.
type fallbackExporter struct {
	sdklog.Exporter
	fallback logrus.FieldLogger
	received *atomic.Uint64
}

func (e fallbackExporter) Export(ctx context.Context, records []sdklog.Record) error {
	e.received.Add(uint64(len(records)))
	if err := e.Exporter.Export(ctx, records); err != nil && e.fallback != nil {
		e.fallback.WithError(err).Warn("Failed to export OpenTelemetry logs")
	}
	return nil
}

// countingProcessor counts the records handed to the batch processor. The batch processor
// overwrites the oldest queued records when its queue is full, and reports that only to the
// OpenTelemetry global logger (silent by default).
// It's needed to warn user when logs get dropped.
type countingProcessor struct {
	sdklog.Processor
	emitted *atomic.Uint64
}

func (p countingProcessor) OnEmit(ctx context.Context, r *sdklog.Record) error {
	p.emitted.Add(1)
	return p.Processor.OnEmit(ctx, r)
}

type otelHook struct {
	*otellogrus.Hook
	provider *sdklog.LoggerProvider
	fallback logrus.FieldLogger
	emitted  *atomic.Uint64
	received *atomic.Uint64
}

type otelConfig struct {
	endpoint string // empty means the exporter's environment variables and defaults
	headers  map[string]string
	levels   []logrus.Level
}

// OtelFromConfigLine builds a batched OTLP/HTTP log output.
// Bare "otel", or an empty URL, uses the exporter's standard environment variables and defaults.
// env is k6's environment, used to check the OTLP protocol variables.
func OtelFromConfigLine(fallback logrus.FieldLogger, line string, env map[string]string) (AsyncHook, error) {
	cfg, err := parseOtelConfigLine(line)
	if err != nil {
		return nil, err
	}

	var opts []otlploghttp.Option
	if cfg.endpoint != "" {
		opts = append(opts, otlploghttp.WithEndpointURL(cfg.endpoint))
	} else if err := checkOtelProtocolEnv(env); err != nil {
		return nil, err
	}
	if len(cfg.headers) > 0 {
		opts = append(opts, otlploghttp.WithHeaders(cfg.headers))
	}

	// Let OTEL_SERVICE_NAME override the k6 default.
	res, err := resource.New(context.Background(),
		resource.WithAttributes(attribute.String("service.name", "k6")), resource.WithFromEnv())
	if err != nil {
		return nil, err
	}
	exporter, err := otlploghttp.New(context.Background(), opts...)
	if err != nil {
		return nil, err
	}

	h := &otelHook{fallback: fallback, emitted: new(atomic.Uint64), received: new(atomic.Uint64)}
	batch := sdklog.NewBatchProcessor(fallbackExporter{Exporter: exporter, fallback: fallback, received: h.received})
	h.provider = sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(countingProcessor{Processor: batch, emitted: h.emitted}),
	)
	h.Hook = otellogrus.NewHook("go.k6.io/k6",
		otellogrus.WithLoggerProvider(h.provider), otellogrus.WithLevels(cfg.levels))
	return h, nil
}

func parseOtelConfigLine(line string) (otelConfig, error) {
	cfg := otelConfig{levels: logrus.AllLevels}
	if line == "otel" {
		return cfg, nil
	}
	if !strings.HasPrefix(line, "otel=") {
		return cfg, errors.New("invalid otel log configuration")
	}
	tokens, err := strvals.Parse(line)
	if err != nil {
		return cfg, errors.New("invalid otel log configuration")
	}
	for _, token := range tokens {
		switch token.Key {
		case "otel":
			cfg.endpoint, err = parseOtelEndpoint(token.Value)
		case "level":
			cfg.levels, err = parseLevels(token.Value)
		default:
			err = cfg.addHeader(token)
		}
		if err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// parseOtelEndpoint validates the URL and appends the OTLP logs path to it, the same way the
// exporter treats OTEL_EXPORTER_OTLP_ENDPOINT. An empty value keeps the environment's endpoint.
func parseOtelEndpoint(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("expected an HTTP or HTTPS log endpoint without credentials, query or fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if !strings.HasSuffix(u.Path, otelLogsPath) {
		u.Path += otelLogsPath
	}
	u.RawPath = ""
	return u.String(), nil
}

func (cfg *otelConfig) addHeader(token strvals.Token) error {
	name, ok := strings.CutPrefix(token.Key, "header.")
	if !ok || name == "" {
		return fmt.Errorf("unknown otel log config key %q", token.Key)
	}
	if !httpguts.ValidHeaderFieldName(name) {
		return fmt.Errorf("invalid otel log header name %q", name)
	}
	if !httpguts.ValidHeaderFieldValue(token.Value) {
		return fmt.Errorf("invalid value for otel log header %q", name)
	}
	if cfg.headers == nil {
		cfg.headers = make(map[string]string)
	}
	cfg.headers[http.CanonicalHeaderKey(name)] = token.Value
	return nil
}

// checkOtelProtocolEnv rejects the OTLP protocols this output can't send. The exporter only
// speaks OTLP over HTTP with protobuf and ignores the protocol environment variables.
func checkOtelProtocolEnv(env map[string]string) error {
	name := "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"
	protocol := env[name]
	if protocol == "" {
		name = "OTEL_EXPORTER_OTLP_PROTOCOL"
		protocol = env[name]
	}
	if protocol != "" && protocol != "http/protobuf" {
		return fmt.Errorf("%s=%q is not supported by the otel log output, only \"http/protobuf\" is", name, protocol)
	}
	return nil
}

func (h *otelHook) Listen(ctx context.Context) {
	<-ctx.Done()
	// Leave time for the command's five-second logger shutdown deadline.
	flush, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	err := h.provider.Shutdown(flush)
	if h.fallback == nil {
		return
	}
	if err != nil {
		h.fallback.WithError(err).Warn("Failed to flush OpenTelemetry logs")
	}
	if dropped := h.emitted.Load() - h.received.Load(); dropped > 0 {
		h.fallback.Warnf("k6 dropped %d log messages that weren't sent to OpenTelemetry, "+
			"because the export queue was full or the final flush timed out", dropped)
	}
}
