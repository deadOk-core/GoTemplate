package grpc_test

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	grpcapi "github.com/deadOk-core/GoTemplate/internal/grpc"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/get"
	watcher "github.com/deadOk-core/GoTemplate/internal/grpc/trip/watchpositions"
	"github.com/deadOk-core/GoTemplate/internal/model"
	watch "github.com/deadOk-core/GoTemplate/internal/usecase/trip/watchpositions"
)

func TestRecoverCoversUnaryAndStreamInterceptorPanics(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	defer goleak.VerifyNone(t, ignore)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctrl := gomock.NewController(t)
	output := NewMocklogHandler(ctrl)
	output.EXPECT().Enabled(gomock.Any(), gomock.Any()).Return(true).AnyTimes()
	errorsLogged := make(chan slog.Record, 2)
	output.EXPECT().Handle(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, record slog.Record) error {
		if record.Level == slog.LevelInfo {
			panic("logging interceptor panic")
		}
		require.Equal(t, slog.LevelError, record.Level)
		require.True(t, trace.SpanContextFromContext(ctx).IsValid())
		errorsLogged <- record.Clone()
		return nil
	}).Times(4)
	recorder := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { require.NoError(t, meters.Shutdown(t.Context())) }()
	traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, traces.Shutdown(t.Context())) }()
	id := uuid.New()
	getter := NewMocktripGetter(ctrl)
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id}, nil)
	watchGetter := NewMockwatchTripGetter(ctrl)
	watchGetter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id, Status: domaintrip.StatusCompleted}, nil)
	updates := watch.NewUseCase(nil, nil, watchGetter, 1)
	server, err := grpcapi.NewServer(nil, get.NewHandler(getter), nil, nil, nil, watcher.NewHandler(updates, time.Second), slog.New(output), meters.Meter("test"), traces.Tracer("test"))
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()); server.GracefulStop(); require.NoError(t, <-served) }()
	client := pb.NewTripServiceClient(conn)
	_, err = client.GetTrip(ctx, &pb.GetTripRequest{TripId: id.String()})
	require.Equal(t, codes.Internal, status.Code(err))
	require.NotContains(t, err.Error(), "logging interceptor panic")
	stream, err := client.WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: id.String()})
	require.NoError(t, err)
	_, err = stream.Recv()
	require.Equal(t, codes.Internal, status.Code(err))
	require.Len(t, errorsLogged, 2)
	spans := recorder.Ended()
	require.Len(t, spans, 2)
	for _, span := range spans {
		require.Equal(t, "Internal", span.Status().Description)
		require.NotEmpty(t, span.Events())
	}
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &data))
	var count uint64
	for _, scope := range data.ScopeMetrics {
		for _, measurement := range scope.Metrics {
			if histogram, ok := measurement.Data.(metricdata.Histogram[float64]); ok {
				for _, point := range histogram.DataPoints {
					code, ok := point.Attributes.Value(attribute.Key("rpc.grpc.status_code"))
					require.True(t, ok)
					require.Equal(t, int64(codes.Internal), code.AsInt64())
					count += point.Count
				}
			}
		}
	}
	require.Equal(t, uint64(2), count)
}
