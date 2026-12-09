package middleware

import (
	"context"
	"runtime/debug"
	"time"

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

type contextStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *contextStream) Context() context.Context { return s.ctx }

func (m *Middleware) StreamTracing(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	md, _ := metadata.FromIncomingContext(stream.Context())
	ctx := propagation.TraceContext{}.Extract(stream.Context(), carrier(md))
	ctx, span := m.tracer.Start(ctx, info.FullMethod, trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	err := next(service, &contextStream{ServerStream: stream, ctx: domainerror.WithLogger(ctx, m.logger)})
	span.SetAttributes(rpcAttributes(info.FullMethod, err)...)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, status.Code(err).String())
	}
	return err
}

func (m *Middleware) StreamLogging(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	started := time.Now()
	err := next(service, stream)
	m.logger.InfoContext(stream.Context(), "gRPC stream handled", "rpc.method", info.FullMethod, "rpc.grpc.status_code", status.Code(err).String(), "duration_ms", float64(time.Since(started).Microseconds())/1000)
	return err
}

func (m *Middleware) StreamMetrics(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	started := time.Now()
	err := next(service, stream)
	m.serverDuration.Record(stream.Context(), time.Since(started).Seconds(), metric.WithAttributes(rpcAttributes(info.FullMethod, err)...))
	return err
}

func (m *Middleware) StreamRecover(service any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) (err error) {
	defer func() {
		if recover() != nil {
			m.logger.ErrorContext(stream.Context(), "gRPC stream panic", "stack", string(debug.Stack()))
			err = status.Error(codes.Internal, "internal server error")
		}
	}()
	return next(service, stream)
}
