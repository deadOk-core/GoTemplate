package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
)

type Middleware struct {
	logger         *slog.Logger
	tracer         trace.Tracer
	serverDuration metric.Float64Histogram
	clientDuration metric.Float64Histogram
}
type carrier metadata.MD

func (c carrier) Get(key string) string {
	values := metadata.MD(c).Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
func (c carrier) Set(key, value string) { metadata.MD(c).Set(key, value) }
func (c carrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for key := range c {
		keys = append(keys, key)
	}
	return keys
}

func New(logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*Middleware, error) {
	server, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(0.05, 0.1, 0.3, 0.8, 1, 2, 5))
	if err != nil {
		return nil, fmt.Errorf("create RPC server duration: %w", err)
	}
	client, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(0.05, 0.1, 0.3, 0.8, 1, 2, 5))
	if err != nil {
		return nil, fmt.Errorf("create RPC client duration: %w", err)
	}
	return &Middleware{logger: logger, tracer: tracer, serverDuration: server, clientDuration: client}, nil
}

func rpcAttributes(method string, err error) []attribute.KeyValue {
	return []attribute.KeyValue{attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(status.Code(err)))}
}

func (m *Middleware) Tracing(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	ctx = propagation.TraceContext{}.Extract(ctx, carrier(md))
	ctx, span := m.tracer.Start(ctx, info.FullMethod, trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	ctx = domainerror.WithLogger(ctx, m.logger)
	response, err := next(ctx, req)
	span.SetAttributes(rpcAttributes(info.FullMethod, err)...)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, status.Code(err).String())
	}
	return response, err
}

func (m *Middleware) Logging(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	started := time.Now()
	response, err := next(ctx, req)
	m.logger.InfoContext(ctx, "gRPC request handled", "rpc.method", info.FullMethod, "rpc.grpc.status_code", status.Code(err).String(), "duration_ms", float64(time.Since(started).Microseconds())/1000)
	return response, err
}

func (m *Middleware) Metrics(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	started := time.Now()
	response, err := next(ctx, req)
	m.serverDuration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(rpcAttributes(info.FullMethod, err)...))
	return response, err
}

func (m *Middleware) Recover(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (response any, err error) {
	defer func() {
		if recover() != nil {
			m.logger.ErrorContext(ctx, "gRPC request panic", "stack", string(debug.Stack()))
			response = nil
			err = status.Error(codes.Internal, "internal server error")
		}
	}()
	return next(ctx, req)
}

func (m *Middleware) Client(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, next grpc.UnaryInvoker, options ...grpc.CallOption) error {
	ctx, span := m.tracer.Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	if md == nil {
		md = metadata.MD{}
	}
	propagation.TraceContext{}.Inject(ctx, carrier(md))
	ctx = metadata.NewOutgoingContext(ctx, md)
	started := time.Now()
	err := next(ctx, method, req, reply, conn, options...)
	attrs := rpcAttributes(method, err)
	m.clientDuration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
	span.SetAttributes(attrs...)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, status.Code(err).String())
	}
	m.logger.InfoContext(ctx, "gRPC client request", "rpc.method", method, "rpc.grpc.status_code", status.Code(err).String())
	return err
}
