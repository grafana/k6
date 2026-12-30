// Package grpcext allows gRPC requests collecting stats info.
package grpcext

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/net/http/httpproxy"

	"go.k6.io/k6/v2/internal/lib/netext/httpdebug"
	"go.k6.io/k6/v2/lib"
	"go.k6.io/k6/v2/metrics"

	protov1 "github.com/golang/protobuf/proto" //nolint:staticcheck,nolintlint // this is the old v1 version
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	grpcstats "google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/emptypb"
)

// proxyFunc returns the proxy URL to use for a target URL, or nil to connect directly.
type proxyFunc func(*url.URL) (*url.URL, error)

// InvokeRequest represents a unary gRPC request.
type InvokeRequest struct {
	Method                 string
	MethodDescriptor       protoreflect.MethodDescriptor
	Timeout                time.Duration
	TagsAndMeta            *metrics.TagsAndMeta
	DiscardResponseMessage bool
	Message                []byte
	Metadata               metadata.MD
}

// InvokeResponse represents a gRPC response.
type InvokeResponse struct {
	Message  any
	Error    any
	Headers  map[string][]string
	Trailers map[string][]string
	Status   codes.Code
}

// StreamRequest represents a gRPC stream request.
type StreamRequest struct {
	Method                 string
	MethodDescriptor       protoreflect.MethodDescriptor
	Timeout                time.Duration
	DiscardResponseMessage bool
	TagsAndMeta            *metrics.TagsAndMeta
	Metadata               metadata.MD
}

// HealthCheckResponse represents a gRPC healthcheck response.
type HealthCheckResponse struct {
	Status healthpb.HealthCheckResponse_ServingStatus
}

type clientConnCloser interface {
	grpc.ClientConnInterface
	Close() error
}

// Conn is a gRPC client connection.
type Conn struct {
	raw   clientConnCloser
	types *protoregistry.Types
	addr  string
}

// DefaultOptions generates an option set
// with common options for requests from a VU.
func DefaultOptions(getState func() *lib.State) []grpc.DialOption {
	dialer := func(ctx context.Context, addr string) (net.Conn, error) {
		return dialGRPCContext(ctx, getState(), addr)
	}

	return []grpc.DialOption{
		grpc.WithBlock(),                  //nolint:staticcheck
		grpc.FailOnNonTempDialError(true), //nolint:staticcheck
		grpc.WithReturnConnectionError(),  //nolint:staticcheck
		grpc.WithStatsHandler(statsHandler{getState: getState}),
		grpc.WithContextDialer(dialer),
	}
}

// dialGRPCContext dials addr with the VU's dialer. With the grpc-proxy feature flag on, it goes
// through the proxy from HTTPS_PROXY (honoring NO_PROXY) when one applies to addr.
func dialGRPCContext(ctx context.Context, state *lib.State, addr string) (net.Conn, error) {
	if state.FeatureFlags == nil || !state.FeatureFlags.GRPCProxy {
		return state.Dialer.DialContext(ctx, "tcp", addr)
	}
	return dialGRPCContextWithProxy(ctx, state, addr, proxyFuncFromEnvironment())
}

// proxyFuncFromEnvironment reads HTTPS_PROXY and NO_PROXY (and their lowercase forms) on every
// call. Unlike http.ProxyFromEnvironment, it doesn't cache them for the life of the process, so a
// change to the environment applies to the next dial.
func proxyFuncFromEnvironment() proxyFunc {
	return httpproxy.FromEnvironment().ProxyFunc()
}

func dialGRPCContextWithProxy(
	ctx context.Context, state *lib.State, addr string, proxy proxyFunc,
) (net.Conn, error) {
	// gRPC runs over TLS or h2c; either way it is tunneled with CONNECT, so ask for the HTTPS proxy.
	proxyURL, err := proxy(&url.URL{Scheme: "https", Host: addr})
	if err != nil {
		return nil, err
	}
	if proxyURL == nil {
		return state.Dialer.DialContext(ctx, "tcp", addr)
	}

	return dialGRPCContextViaProxy(ctx, state, addr, proxyURL)
}

// targetChecker is implemented by dialers that can apply blockHostnames, blacklistIPs and hosts
// to an address without dialing it, such as *netext.Dialer.
type targetChecker interface {
	CheckTargetAddr(addr string) error
}

func dialGRPCContextViaProxy(
	ctx context.Context, state *lib.State, addr string, proxyURL *url.URL,
) (net.Conn, error) {
	proxyAddr, useTLS, err := proxyDialAddress(proxyURL)
	if err != nil {
		return nil, err
	}

	// The VU dialer only dials the proxy, and the target only goes into the CONNECT request, so
	// check the target here, before anything reaches the proxy. This is done without DNS, to keep
	// targets that only the proxy can resolve working. A hostname that resolves to a blocked IP
	// on the proxy side is therefore not caught.
	if checker, ok := state.Dialer.(targetChecker); ok {
		if err := checker.CheckTargetAddr(addr); err != nil {
			return nil, err
		}
	}

	conn, err := state.Dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}

	if useTLS {
		tlsConn := tls.Client(conn, proxyTLSConfig(state.TLSConfig, proxyURL.Hostname()))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("TLS handshake with grpc proxy %s failed: %w", proxyAddr, err)
		}
		conn = tlsConn
	}

	return doHTTPConnectHandshake(ctx, conn, proxyAddr, addr, proxyURL.User)
}

// proxyTLSConfig returns the TLS config for talking to an https:// proxy. Like net/http, it starts
// from the VU's TLS config (so options such as insecureSkipTLSVerify apply), with the proxy's
// host as the server name. NextProtos is cleared because the CONNECT request is plain HTTP/1.1.
func proxyTLSConfig(base *tls.Config, host string) *tls.Config {
	var cfg *tls.Config
	if base != nil {
		cfg = base.Clone()
	} else {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	cfg.ServerName = host
	cfg.NextProtos = nil
	return cfg
}

// proxyDialAddress returns the host:port to dial for proxyURL, and whether the connection to the
// proxy itself uses TLS (an https:// proxy).
func proxyDialAddress(proxyURL *url.URL) (string, bool, error) {
	var defaultPort string
	var useTLS bool
	switch proxyURL.Scheme {
	case "", "http":
		defaultPort = "80"
	case "https":
		defaultPort, useTLS = "443", true
	default:
		return "", false, fmt.Errorf("unsupported grpc proxy scheme %q", proxyURL.Scheme)
	}

	host := proxyURL.Hostname()
	if host == "" {
		return "", false, errors.New("proxy URL has no host")
	}

	port := proxyURL.Port()
	if port == "" {
		port = defaultPort
	}

	return net.JoinHostPort(host, port), useTLS, nil
}

type proxyBufferConn struct {
	net.Conn
	r io.Reader
}

func (c *proxyBufferConn) Read(b []byte) (int, error) {
	return c.r.Read(b)
}

func doHTTPConnectHandshake(
	ctx context.Context, conn net.Conn, proxyAddr, addr string, user *url.Userinfo,
) (result net.Conn, err error) {
	stopCloseOnCancel := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})

	defer func() {
		// Once stopCloseOnCancel returns, the hook has either not run or already closed conn. The
		// context can still have been canceled in between, so always check it afterwards: a
		// canceled dial must not return a connection, even if the handshake raced to completion.
		stopCloseOnCancel()
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			_ = conn.Close()
			result = nil
		}
	}()

	req := (&http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Host: addr},
		Host:   addr,
		Header: make(http.Header),
	}).WithContext(ctx)
	if user != nil {
		username := user.Username()
		password, _ := user.Password()
		auth := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
		req.Header.Set("Proxy-Authorization", "Basic "+auth)
	}

	if err := req.Write(conn); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("failed to write CONNECT request for %s to grpc proxy %s: %w", addr, proxyAddr, err)
	}

	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, req) //nolint:bodyclose // CONNECT success returns the tunnel stream.
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("failed to read CONNECT response for %s from grpc proxy %s: %w", addr, proxyAddr, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CONNECT to %s through grpc proxy %s failed: %s", addr, proxyAddr, resp.Status)
	}
	if reader.Buffered() > 0 {
		// Bytes after the CONNECT response already belong to the tunnel; keep them.
		return &proxyBufferConn{Conn: conn, r: reader}, nil
	}
	return conn, nil
}

// Dial establish a gRPC connection.
func Dial(ctx context.Context, addr string, types *protoregistry.Types, options ...grpc.DialOption) (*Conn, error) {
	conn, err := grpc.DialContext(ctx, addr, options...) //nolint:staticcheck
	if err != nil {
		return nil, err
	}
	return &Conn{
		raw:   conn,
		types: types,
		addr:  addr,
	}, nil
}

// Reflect returns using the reflection the FileDescriptorSet describing the service.
func (c *Conn) Reflect(ctx context.Context) (*descriptorpb.FileDescriptorSet, error) {
	rc := reflectionClient{Conn: c.raw}
	return rc.Reflect(ctx)
}

// HealthCheck executes a unary gRPC healthcheck Check call.
func (c *Conn) HealthCheck(
	ctx context.Context, svc string, tagsAndMeta *metrics.TagsAndMeta,
) (*HealthCheckResponse, error) {
	ctx = withRPCState(ctx, &rpcState{tagsAndMeta: tagsAndMeta, addr: c.addr})
	healthClient := healthpb.NewHealthClient(c.raw)
	res, err := healthClient.Check(ctx, &healthpb.HealthCheckRequest{Service: svc})
	if err != nil {
		return nil, err
	}

	return &HealthCheckResponse{Status: res.GetStatus()}, nil
}

// Invoke executes a unary gRPC request.
func (c *Conn) Invoke(
	ctx context.Context,
	req InvokeRequest,
	opts ...grpc.CallOption,
) (*InvokeResponse, error) {
	if req.Method == "" {
		return nil, fmt.Errorf("url is required")
	}

	if req.MethodDescriptor == nil {
		return nil, fmt.Errorf("request method descriptor is required")
	}
	if len(req.Message) == 0 {
		return nil, fmt.Errorf("request message is required")
	}

	if req.Timeout != time.Duration(0) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	ctx = metadata.NewOutgoingContext(ctx, req.Metadata)

	reqdm := dynamicpb.NewMessage(req.MethodDescriptor.Input())
	if err := (protojson.UnmarshalOptions{Resolver: c.types}).Unmarshal(req.Message, reqdm); err != nil {
		return nil, fmt.Errorf("unable to serialise request object to protocol buffer: %w", err)
	}

	ctx = withRPCState(ctx, &rpcState{tagsAndMeta: req.TagsAndMeta, addr: c.addr})

	var resp *dynamicpb.Message
	if req.DiscardResponseMessage {
		resp = dynamicpb.NewMessage((&emptypb.Empty{}).ProtoReflect().Descriptor())
	} else {
		resp = dynamicpb.NewMessage(req.MethodDescriptor.Output())
	}

	header, trailer := metadata.New(nil), metadata.New(nil)

	copts := make([]grpc.CallOption, 0, len(opts)+2)
	copts = append(copts, opts...)
	copts = append(copts, grpc.Header(&header), grpc.Trailer(&trailer))

	err := c.raw.Invoke(ctx, req.Method, reqdm, resp, copts...)

	response := InvokeResponse{
		Headers:  header,
		Trailers: trailer,
	}

	marshaler := protojson.MarshalOptions{EmitUnpopulated: true, Resolver: c.types}

	if err != nil {
		response.Status, response.Error = convertInvokeError(err, c.types)
	}

	if resp != nil && !req.DiscardResponseMessage {
		msg, err := convert(marshaler, resp)
		if err != nil {
			return nil, fmt.Errorf("unable to convert response object to JSON: %w", err)
		}

		response.Message = msg
	}
	return &response, nil
}

// combinedResolver checks user-loaded types first, then falls back to the global registry.
// This ensures both standard Google types (google.rpc.ErrorInfo, etc.) and user-defined
// types loaded via client.load() are resolved correctly when marshaling error details.
type combinedResolver struct {
	user *protoregistry.Types
}

func (r combinedResolver) FindMessageByName(msg protoreflect.FullName) (protoreflect.MessageType, error) {
	if r.user == nil {
		return protoregistry.GlobalTypes.FindMessageByName(msg)
	}
	if t, err := r.user.FindMessageByName(msg); err == nil {
		return t, nil
	}
	return protoregistry.GlobalTypes.FindMessageByName(msg)
}

func (r combinedResolver) FindMessageByURL(url string) (protoreflect.MessageType, error) {
	if r.user == nil {
		return protoregistry.GlobalTypes.FindMessageByURL(url)
	}
	if t, err := r.user.FindMessageByURL(url); err == nil {
		return t, nil
	}
	return protoregistry.GlobalTypes.FindMessageByURL(url)
}

func (r combinedResolver) FindExtensionByName(field protoreflect.FullName) (protoreflect.ExtensionType, error) {
	if r.user == nil {
		return protoregistry.GlobalTypes.FindExtensionByName(field)
	}
	if t, err := r.user.FindExtensionByName(field); err == nil {
		return t, nil
	}
	return protoregistry.GlobalTypes.FindExtensionByName(field)
}

func (r combinedResolver) FindExtensionByNumber(
	msg protoreflect.FullName, field protoreflect.FieldNumber,
) (protoreflect.ExtensionType, error) {
	if r.user == nil {
		return protoregistry.GlobalTypes.FindExtensionByNumber(msg, field)
	}
	if t, err := r.user.FindExtensionByNumber(msg, field); err == nil {
		return t, nil
	}
	return protoregistry.GlobalTypes.FindExtensionByNumber(msg, field)
}

// convertInvokeError converts a gRPC invocation error into a status code and
// a JSON-serializable error map. Rich error details from the
// grpc-status-details-bin trailer are already parsed by grpc-go on the client
// side, so status.Convert(err) carries them.
func convertInvokeError(err error, userTypes *protoregistry.Types) (codes.Code, map[string]any) {
	sterr := status.Convert(err)

	// (rogchap) when you access a JSON property in Sobek, you are actually accessing the underling
	// Go type (struct, map, slice etc); because these are dynamic messages the Unmarshaled JSON does
	// not map back to a "real" field or value (as a normal Go type would). If we don't marshal and then
	// unmarshal back to a map, you will get "undefined" when accessing JSON properties, even when
	// JSON.Stringify() shows the object to be correctly present.

	// combinedResolver checks user-loaded types first, then falls back to the global registry,
	// so both standard Google types and user-defined types in error details are resolved correctly.
	errorMarshaler := protojson.MarshalOptions{EmitUnpopulated: true, Resolver: combinedResolver{user: userTypes}}
	raw, err := errorMarshaler.Marshal(sterr.Proto())
	if err != nil {
		return sterr.Code(), map[string]any{
			"code":    int32(sterr.Code()), //nolint:gosec // gRPC codes are 0-16, always within int32 range
			"message": sterr.Message(),
			"details": []any{},
		}
	}
	errMsg := make(map[string]any)
	if err = json.Unmarshal(raw, &errMsg); err != nil {
		return sterr.Code(), map[string]any{
			"code":    int32(sterr.Code()), //nolint:gosec // gRPC codes are 0-16, always within int32 range
			"message": sterr.Message(),
			"details": []any{},
		}
	}
	return sterr.Code(), errMsg
}

// NewStream creates a new gRPC stream.
func (c *Conn) NewStream(
	ctx context.Context,
	req StreamRequest,
	opts ...grpc.CallOption,
) (*Stream, error) {
	ctx = metadata.NewOutgoingContext(ctx, req.Metadata)

	ctx = withRPCState(ctx, &rpcState{tagsAndMeta: req.TagsAndMeta, addr: c.addr})

	stream, err := c.raw.NewStream(ctx, &grpc.StreamDesc{
		StreamName:    string(req.MethodDescriptor.Name()),
		ServerStreams: req.MethodDescriptor.IsStreamingServer(),
		ClientStreams: req.MethodDescriptor.IsStreamingClient(),
	}, req.Method, opts...)
	if err != nil {
		return nil, err
	}

	return &Stream{
		raw:                    stream,
		method:                 req.Method,
		methodDescriptor:       req.MethodDescriptor,
		discardResponseMessage: req.DiscardResponseMessage,
		marshaler:              protojson.MarshalOptions{Resolver: c.types, EmitUnpopulated: true},
		unmarshaler:            protojson.UnmarshalOptions{Resolver: c.types},
	}, nil
}

// Close closes the underhood connection.
func (c *Conn) Close() error {
	return c.raw.Close()
}

type statsHandler struct {
	getState func() *lib.State
}

// TagConn implements the grpcstats.Handler interface
func (statsHandler) TagConn(ctx context.Context, _ *grpcstats.ConnTagInfo) context.Context { // noop
	return ctx
}

// HandleConn implements the grpcstats.Handler interface
func (statsHandler) HandleConn(context.Context, grpcstats.ConnStats) {
	// noop
}

// TagRPC implements the grpcstats.Handler interface. With tracing enabled, it starts the span
// of the RPCs of the script, ended on their End stats.
func (h statsHandler) TagRPC(ctx context.Context, info *grpcstats.RPCTagInfo) context.Context {
	// The RPCs made by k6 itself, e.g. the reflection ones, have no RPC state, and aren't traced.
	stateRPC := getRPCState(ctx)
	if stateRPC == nil {
		return ctx
	}
	if state := h.getState(); state != nil && state.Tracer != nil {
		ctx = startSpan(ctx, state.Tracer, info.FullMethodName, stateRPC)
	}
	return ctx
}

// HandleRPC implements the grpcstats.Handler interface
func (h statsHandler) HandleRPC(ctx context.Context, stat grpcstats.RPCStats) {
	state := h.getState()
	stateRPC := getRPCState(ctx)

	// If the request is done by the reflection handler then the tags will be
	// nil. In this case, we can reuse the VU.State's Tags.
	if stateRPC == nil {
		// TODO: investigate this more, there has to be a way to fix it :/
		ctm := state.Tags.GetCurrentValues()
		stateRPC = &rpcState{tagsAndMeta: &ctm}
	}

	switch s := stat.(type) {
	case *grpcstats.OutHeader:
		setPeerAttributes(ctx, s.RemoteAddr)
		// TODO: figure out something better, e.g. via TagConn() or TagRPC()?
		if state.Options.SystemTags.Has(metrics.TagIP) && s.RemoteAddr != nil {
			if ip, _, err := net.SplitHostPort(s.RemoteAddr.String()); err == nil {
				stateRPC.tagsAndMeta.SetSystemTagOrMeta(metrics.TagIP, ip)
			}
		}
	case *grpcstats.End:
		if state.Options.SystemTags.Has(metrics.TagStatus) {
			stateRPC.tagsAndMeta.SetSystemTagOrMeta(metrics.TagStatus, strconv.Itoa(int(status.Code(s.Error))))
		}

		metrics.PushIfNotDone(ctx, state.Samples, metrics.Sample{
			TimeSeries: metrics.TimeSeries{
				Metric: state.BuiltinMetrics.GRPCReqDuration,
				Tags:   stateRPC.tagsAndMeta.Tags,
			},
			Time:     s.EndTime,
			Metadata: stateRPC.tagsAndMeta.Metadata,
			Value:    metrics.D(s.EndTime.Sub(s.BeginTime)),
		})
		endSpan(ctx, s.Error)
	}

	// (rogchap) Re-using --http-debug flag as gRPC is technically still HTTP
	if state.Options.HTTPDebug.String != "" {
		logger := state.Logger.WithField("source", "http-debug")
		DebugStat(logger, stat, state.Options.HTTPDebug.String, state.Options.HTTPDebugRedact.Bool)
	}
}

// DebugStat prints debugging information based on RPCStats.
func DebugStat(logger logrus.FieldLogger, stat grpcstats.RPCStats, httpDebugOption string, redact bool) {
	switch s := stat.(type) {
	case *grpcstats.OutHeader:
		logger.Infof("Out Header:\nFull Method: %s\nRemote Address: %s\n%s\n",
			s.FullMethod, s.RemoteAddr, formatMetadata(s.Header, redact))
	case *grpcstats.OutTrailer:
		if len(s.Trailer) > 0 {
			logger.Infof("Out Trailer:\n%s\n", formatMetadata(s.Trailer, redact))
		}
	case *grpcstats.OutPayload:
		if httpDebugOption == "full" {
			logger.Infof("Out Payload:\nWire Length: %d\nSent Time: %s\n%s\n\n",
				s.WireLength, s.SentTime, formatPayload(s.Payload))
		}
	case *grpcstats.InHeader:
		if len(s.Header) > 0 {
			logger.Infof("In Header:\nWire Length: %d\n%s\n", s.WireLength, formatMetadata(s.Header, redact))
		}
	case *grpcstats.InTrailer:
		if len(s.Trailer) > 0 {
			logger.Infof("In Trailer:\nWire Length: %d\n%s\n", s.WireLength, formatMetadata(s.Trailer, redact))
		}
	case *grpcstats.InPayload:
		if httpDebugOption == "full" {
			logger.Infof("In Payload:\nWire Length: %d\nReceived Time: %s\n%s\n\n",
				s.WireLength, s.RecvTime, formatPayload(s.Payload))
		}
	}
}

func formatMetadata(md metadata.MD, redact bool) string {
	var sb strings.Builder
	for k, v := range md {
		if redact && httpdebug.IsSensitive(k) {
			redacted := make([]string, len(v))
			for i, value := range v {
				if value != "" {
					value = httpdebug.RedactValue(k, value)
				}
				redacted[i] = value
			}
			v = redacted
		}
		sb.WriteString(k)
		sb.WriteString(": ")
		sb.WriteString(strings.Join(v, ", "))
		sb.WriteRune('\n')
	}

	return sb.String()
}

func formatPayload(payload any) string {
	msg, ok := payload.(proto.Message)
	if !ok {
		// check to see if we are dealing with a APIv1 message
		msgV1, ok := payload.(protov1.Message)
		if !ok {
			return ""
		}
		msg = protov1.MessageV2(msgV1)
	}

	marshaler := prototext.MarshalOptions{
		Multiline: true,
		Indent:    "  ",
	}
	b, err := marshaler.Marshal(msg)
	if err != nil {
		return ""
	}
	return string(b)
}

type contextKey string

var ctxKeyRPCState = contextKey("rpcState") //nolint:gochecknoglobals

type rpcState struct {
	tagsAndMeta *metrics.TagsAndMeta
	// addr is the target of the connection, e.g. host:port.
	addr string
}

func withRPCState(ctx context.Context, rpcState *rpcState) context.Context {
	return context.WithValue(ctx, ctxKeyRPCState, rpcState)
}

func getRPCState(ctx context.Context) *rpcState {
	v := ctx.Value(ctxKeyRPCState)
	if v == nil {
		return nil
	}
	return v.(*rpcState) //nolint: forcetypeassert
}
