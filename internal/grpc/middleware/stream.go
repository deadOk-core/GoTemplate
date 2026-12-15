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
	rememberPanicContext(ctx)
	returned := false
	defer func() {
		if !returned {
			span.RecordError(status.Error(codes.Internal, "internal server error"))
			span.SetAttributes(rpcAttributes(info.FullMethod, status.Error(codes.Internal, "internal server error"))...)
			span.SetStatus(otelcodes.Error, "Internal")
		}
		span.End()
	}()
	err := next(service, &contextStream{ServerStream: stream, ctx: ctx})
	returned = true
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
	m.logRequest(stream.Context(), "gRPC stream handled", info.FullMethod, started, err)
	return err
}

func (m *Middleware) StreamMetrics(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	started := time.Now()
	returned := false
	defer func() {
		if !returned {
			m.serverDuration.Record(stream.Context(), time.Since(started).Seconds(), metric.WithAttributes(rpcAttributes(info.FullMethod, status.Error(codes.Internal, "internal server error"))...))
		}
	}()
	err := next(service, stream)
	returned = true
	m.serverDuration.Record(stream.Context(), time.Since(started).Seconds(), metric.WithAttributes(rpcAttributes(info.FullMethod, err)...))
	return err
}

func (m *Middleware) StreamRecover(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) (err error) {
	scope := &panicContext{ctx: stream.Context()}
	stream = &contextStream{ServerStream: stream, ctx: context.WithValue(stream.Context(), panicContextKey{}, scope)}
	defer func() {
		if recover() != nil {
			m.logger.ErrorContext(scope.ctx, "gRPC stream panic", "rpc.method", info.FullMethod, "rpc.grpc.status_code", codes.Internal.String(), "stack", string(debug.Stack()))
			err = status.Error(codes.Internal, "internal server error")
		}
	}()
	return next(service, stream)
}
