package grpc_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	grpcapi "github.com/deadOk-core/GoTemplate/internal/grpc"
	watcher "github.com/deadOk-core/GoTemplate/internal/grpc/trip/watchpositions"
	"github.com/deadOk-core/GoTemplate/internal/model"
	watch "github.com/deadOk-core/GoTemplate/internal/usecase/trip/watchpositions"
)

func TestWatchOverGRPCBroadcastCancelFinishAndShutdown(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	defer goleak.VerifyNone(t, ignore)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctrl := gomock.NewController(t)
	creator, finisher, getter := NewMockpositionCreator(ctrl), NewMocktripFinisher(ctrl), NewMockwatchTripGetter(ctrl)
	updates := watch.NewUseCase(creator, finisher, getter, 2)
	recorder := tracetest.NewSpanRecorder()
	traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, traces.Shutdown(t.Context())) }()
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { require.NoError(t, meters.Shutdown(t.Context())) }()
	ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs("traceparent", "00-11111111111111111111111111111111-2222222222222222-01"))
	server, err := grpcapi.NewServer(nil, nil, nil, nil, nil, watcher.NewHandler(updates, time.Second), slog.New(slog.DiscardHandler), meters.Meter("test"), traces.Tracer("test"))
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()); server.GracefulStop(); require.NoError(t, <-served) }()
	client := pb.NewTripServiceClient(conn)
	id := uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id, Status: domaintrip.StatusActive}, nil).AnyTimes()
	open := func(ctx context.Context, id uuid.UUID) grpc.ServerStreamingClient[pb.Position] {
		stream, err := client.WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: id.String()})
		require.NoError(t, err)
		_, err = stream.Header()
		require.NoError(t, err)
		return stream
	}
	first := open(ctx, id)
	secondCtx, stopSecond := context.WithCancel(ctx)
	second := open(secondCtx, id)
	point := model.TripPosition{ID: 42, TripID: id, PositionParams: domaintrip.PositionParams{Latitude: 55, Longitude: 37, RecordedAt: time.Now().UTC()}}
	creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).Return(point, nil).Times(2)
	_, err = updates.Create(ctx, id, point.PositionParams)
	require.NoError(t, err)
	for _, stream := range []grpc.ServerStreamingClient[pb.Position]{first, second} {
		got, err := stream.Recv()
		require.NoError(t, err)
		require.Equal(t, point.ID, got.GetId())
		require.Equal(t, id.String(), got.GetTripId())
	}
	stopSecond()
	_, err = second.Recv()
	require.Equal(t, codes.Canceled, status.Code(err))
	_, err = updates.Create(ctx, id, point.PositionParams)
	require.NoError(t, err)
	finisher.EXPECT().Finish(gomock.Any(), id).Return(model.Trip{ID: id, Status: domaintrip.StatusCompleted}, nil)
	_, err = updates.Finish(ctx, id)
	require.NoError(t, err)
	_, err = first.Recv()
	require.NoError(t, err)
	_, err = first.Recv()
	require.ErrorIs(t, err, io.EOF)
	third := open(ctx, id)
	stopped := make(chan struct{})
	go func() { server.GracefulStop(); close(stopped) }()
	_, err = third.Recv()
	require.Equal(t, codes.Unavailable, status.Code(err))
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("shutdown left an open stream")
	}
	spans := recorder.Ended()
	require.Len(t, spans, 3)
	for _, span := range spans {
		require.Equal(t, "11111111111111111111111111111111", span.SpanContext().TraceID().String())
		require.Equal(t, "2222222222222222", span.Parent().SpanID().String())
	}
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &data))
	var points uint64
	for _, scope := range data.ScopeMetrics {
		for _, measurement := range scope.Metrics {
			if histogram, ok := measurement.Data.(metricdata.Histogram[float64]); ok {
				for _, point := range histogram.DataPoints {
					method, ok := point.Attributes.Value(attribute.Key("rpc.method"))
					require.True(t, ok)
					require.Equal(t, pb.TripService_WatchTripPositions_FullMethodName, method.AsString())
					points += point.Count
				}
			}
		}
	}
	require.Equal(t, uint64(3), points)
}

func TestWatchOverGRPCValidationAndCompleted(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctrl := gomock.NewController(t)
	getter := NewMockwatchTripGetter(ctrl)
	updates := watch.NewUseCase(nil, nil, getter, 1)
	server, err := grpcapi.NewServer(nil, nil, nil, nil, nil, watcher.NewHandler(updates, time.Second), slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()); server.GracefulStop(); require.NoError(t, <-served) }()
	client := pb.NewTripServiceClient(conn)
	missing, completed, panicking := uuid.New(), uuid.New(), uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), missing).Return(model.Trip{}, domaintrip.ErrTripNotFound)
	getter.EXPECT().GetByID(gomock.Any(), completed).Return(model.Trip{Status: domaintrip.StatusCompleted}, nil)
	getter.EXPECT().GetByID(gomock.Any(), panicking).DoAndReturn(func(context.Context, uuid.UUID) (model.Trip, error) { panic("must be recovered") })
	for _, test := range []struct {
		id   string
		code codes.Code
	}{
		{"bad", codes.InvalidArgument}, {missing.String(), codes.NotFound}, {completed.String(), codes.OK}, {panicking.String(), codes.Internal},
	} {
		stream, err := client.WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: test.id})
		require.NoError(t, err)
		_, err = stream.Recv()
		if test.code == codes.OK {
			require.ErrorIs(t, err, io.EOF)
		} else {
			require.Equal(t, test.code, status.Code(err))
		}
	}
}

func TestSlowWatchOverGRPCDoesNotBlockFastClient(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	defer goleak.VerifyNone(t, ignore)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ctrl := gomock.NewController(t)
	getter, creator := NewMockwatchTripGetter(ctrl), NewMockpositionCreator(ctrl)
	updates := watch.NewUseCase(creator, nil, getter, 64)
	server, err := grpcapi.NewServer(nil, nil, nil, nil, nil, watcher.NewHandler(updates, time.Second), slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithInitialWindowSize(65535), grpc.WithInitialConnWindowSize(65535))
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()); server.GracefulStop(); require.NoError(t, <-served) }()
	client := pb.NewTripServiceClient(conn)
	id := uuid.New()
	getter.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id}, nil).Times(2)
	open := func() grpc.ServerStreamingClient[pb.Position] {
		stream, err := client.WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: id.String()})
		require.NoError(t, err)
		_, err = stream.Header()
		require.NoError(t, err)
		return stream
	}
	slow, fast := open(), open()
	point := model.TripPosition{ID: 1, TripID: id, PositionParams: domaintrip.PositionParams{Latitude: 55, Longitude: 37, RecordedAt: time.Now().UTC()}}
	creator.EXPECT().Create(gomock.Any(), id, gomock.Any()).Return(point, nil).Times(5000)
	for range 5000 {
		_, err = updates.Create(ctx, id, point.PositionParams)
		require.NoError(t, err)
		got, err := fast.Recv()
		require.NoError(t, err)
		require.Equal(t, point.ID, got.GetId())
	}
	for {
		_, err = slow.Recv()
		if err != nil {
			break
		}
	}
	require.Equal(t, codes.ResourceExhausted, status.Code(err))
}
