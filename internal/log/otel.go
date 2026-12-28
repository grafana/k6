package log

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/contrib/bridges/otellogrus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	"golang.org/x/net/http/httpguts"

	"go.k6.io/k6/v2/internal/lib/strvals"
)

const (
	otelLogsPath            = "/v1/logs"
	defaultOtelFlushTimeout = 4 * time.Second
	// otelMsgMaxSize matches Loki's default 1MB message cap (in Unicode code points / runes).
	// TODO: consider moving to log.go and have it re-used by Loki output.
	otelMsgMaxSize = 1024 * 1024
)

// fallbackExporter logs export errors to the fallback logger instead of returning them to the
// BatchProcessor, which would otherwise pass them to otel.Handle -> stdlog -> the primary logger
// and cause an export-error feedback loop. It also counts the records whose export has completed
// before the context was done.
type fallbackExporter struct {
	sdklog.Exporter
	fallback logrus.FieldLogger
	received *atomic.Uint64
}

func (e fallbackExporter) Export(ctx context.Context, records []sdklog.Record) error {
	if err := e.Exporter.Export(ctx, records); err != nil && e.fallback != nil {
		e.fallback.WithError(err).Warn("Failed to export OpenTelemetry logs")
	}
	// Records cut off by the flush deadline must be reported as dropped.
	if ctx.Err() == nil {
		e.received.Add(uint64(len(records)))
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
	provider     *sdklog.LoggerProvider
	fallback     logrus.FieldLogger
	emitted      *atomic.Uint64
	received     *atomic.Uint64
	flushTimeout time.Duration
}

// Fire normalizes typed-nil error values in entry.Data and truncates oversized messages on a
// shallow copy of entry before forwarding to otellogrus.Hook. (Without normalization,
// `otellogrus.Hook` calls Error() on typed-nil errors and can panic.)
// Other hooks and outputs continue to see the original entry.
func (h *otelHook) Fire(entry *logrus.Entry) error {
	var data logrus.Fields
	for k, v := range entry.Data {
		if !isTypedNilError(v) {
			continue
		}
		if data == nil {
			data = maps.Clone(entry.Data)
		}
		data[k] = nil
	}

	msg, truncated := truncateLogMessage(entry.Message, otelMsgMaxSize)
	if data != nil || truncated {
		cloned := *entry
		if data != nil {
			cloned.Data = data
		}
		cloned.Message = msg
		entry = &cloned
	}
	return h.Hook.Fire(entry)
}

// truncateLogMessage caps msg to maxSize Unicode code points (runes), matching Loki's msgMaxSize
// semantics: when the rune count exceeds maxSize, the first and last maxSize/2 runes are retained
// around "... omitting <runeCount-maxSize> characters ...". The returned string is freshly built
// so the original oversized backing string is not retained, and the full message is never
// converted to []rune. Because the omission marker is inserted between the retained head and tail,
// the truncated result can exceed maxSize runes for small limits (and by the marker's length in
// general).
// TODO: consider moving to log.go and have it re-used by Loki output.
func truncateLogMessage(msg string, maxSize int) (string, bool) {
	if maxSize <= 0 || len(msg) <= maxSize {
		return msg, false
	}

	runeCount := utf8.RuneCountInString(msg)
	if runeCount <= maxSize {
		return msg, false
	}

	half := maxSize / 2
	headEnd := 0
	for range half {
		_, size := utf8.DecodeRuneInString(msg[headEnd:])
		headEnd += size
	}
	tailStart := len(msg)
	for range half {
		_, size := utf8.DecodeLastRuneInString(msg[:tailStart])
		tailStart -= size
	}

	var numBuf [20]byte
	omitted := strconv.AppendInt(numBuf[:0], int64(runeCount-maxSize), 10)

	const (
		omitPrefix = "... omitting "
		omitSuffix = " characters ..."
	)
	var b strings.Builder
	b.Grow(headEnd + len(omitPrefix) + len(omitted) + len(omitSuffix) + (len(msg) - tailStart))
	b.WriteString(msg[:headEnd])
	b.WriteString(omitPrefix)
	b.Write(omitted)
	b.WriteString(omitSuffix)
	b.WriteString(msg[tailStart:])
	return b.String(), true
}

func isTypedNilError(v any) bool {
	if _, ok := v.(error); !ok {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

func newOtelHook(
	res *resource.Resource, exporter sdklog.Exporter, fallback logrus.FieldLogger, levels []logrus.Level,
) *otelHook {
	h := &otelHook{
		fallback:     fallback,
		emitted:      new(atomic.Uint64),
		received:     new(atomic.Uint64),
		flushTimeout: defaultOtelFlushTimeout,
	}
	batch := sdklog.NewBatchProcessor(fallbackExporter{Exporter: exporter, fallback: fallback, received: h.received})
	h.provider = sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(countingProcessor{Processor: batch, emitted: h.emitted}),
	)
	h.Hook = otellogrus.NewHook("go.k6.io/k6",
		otellogrus.WithLoggerProvider(h.provider), otellogrus.WithLevels(levels))
	return h
}

type otelConfig struct {
	endpoint string // empty means the exporter's environment variables and defaults
	headers  map[string]string
	levels   []logrus.Level
}

// OtelFromConfigLine builds a batched OTLP/HTTP log output.
// Bare "otel" or an empty URL followed by options such as "otel=,level=info"
// uses the exporter's standard environment variables and defaults.
// Note, "otel=" is invalid.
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

	return newOtelHook(res, exporter, fallback, cfg.levels), nil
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
		return cfg, fmt.Errorf("invalid otel log configuration: %w", err)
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

// parseOtelEndpoint validates an inline endpoint URL and appends the OTLP logs path (/v1/logs)
// unless it's already present. An empty value keeps the environment's endpoint.
func parseOtelEndpoint(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("expected an HTTP or HTTPS log endpoint without credentials, query or fragment")
	}
	if strings.HasSuffix(u.EscapedPath(), "/") {
		u.Path = strings.TrimSuffix(u.Path, "/")
		if u.RawPath != "" {
			u.RawPath = strings.TrimSuffix(u.RawPath, "/")
		}
	}
	if !strings.HasSuffix(u.EscapedPath(), otelLogsPath) {
		u.Path += otelLogsPath
		if u.RawPath != "" {
			u.RawPath += otelLogsPath
		}
	}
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
	flush, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.flushTimeout)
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
