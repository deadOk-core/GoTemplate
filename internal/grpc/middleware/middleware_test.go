package middleware_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	apitrace "go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/deadOk-core/GoTemplate/internal/grpc/middleware"
)

func TestInterceptorsRecoverTraceAndMeasure(t *testing.T) {
	var log bytes.Buffer
	reader := metric.NewManualReader()
	meters := metric.NewMeterProvider(metric.WithReader(reader))
	defer func() { require.NoError(t, meters.Shutdown(t.Context())) }()
	recorder := tracetest.NewSpanRecorder()
	traces := trace.NewTracerProvider(trace.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, traces.Shutdown(t.Context())) }()
	m, err := middleware.New(slog.New(slog.NewJSONHandler(&log, nil)), meters.Meter("test"), traces.Tracer("test"))
	require.NoError(t, err)
	traceID := "0102030405060708090a0b0c0d0e0f10"
	parent := "0102030405060708"
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("traceparent", "00-"+traceID+"-"+parent+"-01"))
	info := &grpc.UnaryServerInfo{FullMethod: "/tripgo.trip.v1.TripService/GetTrip"}
	for _, panicRequest := range []bool{false, true} {
		_, err = m.Tracing(ctx, nil, info, func(ctx context.Context, req any) (any, error) {
			return m.Logging(ctx, req, info, func(ctx context.Context, req any) (any, error) {
				return m.Metrics(ctx, req, info, func(ctx context.Context, req any) (any, error) {
					return m.Recover(ctx, req, info, func(ctx context.Context, _ any) (any, error) {
						require.True(t, apitrace.SpanContextFromContext(ctx).IsValid())
						if panicRequest {
							panic("must not escape")
						}
						return "ok", nil
					})
				})
			})
		})
		want := codes.OK
		if panicRequest {
			want = codes.Internal
		}
		assert.Equal(t, want, status.Code(err))
	}
	spans := recorder.Ended()
	require.Len(t, spans, 2)
	assert.Equal(t, traceID, spans[0].SpanContext().TraceID().String())
	assert.Equal(t, parent, spans[0].Parent().SpanID().String())
	assert.Contains(t, log.String(), "gRPC request panic")
	assert.Contains(t, log.String(), "Internal")
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &data))
	require.Len(t, data.ScopeMetrics, 1)
	histogram, ok := data.ScopeMetrics[0].Metrics[0].Data.(metricdata.Histogram[float64])
	require.True(t, ok)
	require.Len(t, histogram.DataPoints, 2)
}

func TestClientCodesAndPropagation(t *testing.T) {
	reader := metric.NewManualReader()
	meters := metric.NewMeterProvider(metric.WithReader(reader))
	defer func() { require.NoError(t, meters.Shutdown(t.Context())) }()
	recorder := tracetest.NewSpanRecorder()
	traces := trace.NewTracerProvider(trace.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, traces.Shutdown(t.Context())) }()
	var log bytes.Buffer
	m, err := middleware.New(slog.New(slog.NewJSONHandler(&log, nil)), meters.Meter("test"), traces.Tracer("test"))
	require.NoError(t, err)
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("existing", "keep"))
		err = m.Client(ctx, "/tripgo.push.v1.PushService/SendPush", nil, nil, nil, func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
			md, _ := metadata.FromOutgoingContext(ctx)
			require.Len(t, md.Get("traceparent"), 1)
			assert.Equal(t, []string{"keep"}, md.Get("existing"))
			return status.Error(code, "response")
		})
		assert.Equal(t, code, status.Code(err))
		md, _ := metadata.FromOutgoingContext(ctx)
		assert.Empty(t, md.Get("traceparent"))
		assert.Contains(t, log.String(), code.String())
	}
	assert.Len(t, recorder.Ended(), 4)
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &data))
	histogram, ok := data.ScopeMetrics[0].Metrics[0].Data.(metricdata.Histogram[float64])
	require.True(t, ok)
	codesSeen := map[int64]bool{}
	for _, point := range histogram.DataPoints {
		value, exists := point.Attributes.Value(attribute.Key("rpc.grpc.status_code"))
		require.True(t, exists)
		codesSeen[value.AsInt64()] = true
		assert.Equal(t, uint64(1), point.Count)
	}
	assert.Len(t, codesSeen, 4)
}
