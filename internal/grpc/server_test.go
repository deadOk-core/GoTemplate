package grpc_test

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	grpcapi "github.com/deadOk-core/GoTemplate/internal/grpc"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/get"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

var _ tripGetter = (*MocktripGetter)(nil)

type closingListener struct {
	net.Listener
	closed chan struct{}
	once   sync.Once
}

func (l *closingListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

func TestServerHealthReflectionAndGracefulStop(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, ignore) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	getter := NewMocktripGetter(gomock.NewController(t))
	server, err := grpcapi.NewServer(nil, get.NewHandler(getter), nil, nil, nil, nil, slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	tracked := &closingListener{Listener: listener, closed: make(chan struct{})}
	served := make(chan error, 1)
	go func() { served <- server.Serve(tracked) }()
	conn, err := grpclib.NewClient(listener.Addr().String(), grpclib.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()); server.GracefulStop(); require.NoError(t, <-served) })
	health, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{Service: pb.TripService_ServiceDesc.ServiceName})
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, health.GetStatus())
	stream, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(ctx)
	require.NoError(t, err)
	require.NoError(t, stream.Send(&reflectionpb.ServerReflectionRequest{MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{ListServices: ""}}))
	services, err := stream.Recv()
	require.NoError(t, err)
	names := make([]string, 0, len(services.GetListServicesResponse().GetService()))
	for _, service := range services.GetListServicesResponse().GetService() {
		names = append(names, service.GetName())
	}
	assert.Contains(t, names, pb.TripService_ServiceDesc.ServiceName)
	require.NoError(t, stream.CloseSend())
	_, _ = stream.Recv()
	id := uuid.New()
	started := make(chan struct{})
	release := make(chan struct{})
	getter.EXPECT().GetByID(gomock.Any(), id).DoAndReturn(func(ctx context.Context, id uuid.UUID) (model.Trip, error) {
		close(started)
		select {
		case <-release:
			return model.Trip{ID: id}, nil
		case <-ctx.Done():
			return model.Trip{}, ctx.Err()
		}
	})
	result := make(chan error, 1)
	go func() {
		response, err := pb.NewTripServiceClient(conn).GetTrip(ctx, &pb.GetTripRequest{TripId: id.String()})
		if err == nil && response.GetId() != id.String() {
			err = context.Canceled
		}
		result <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	stopped := make(chan struct{})
	go func() { server.GracefulStop(); close(stopped) }()
	select {
	case <-tracked.closed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-stopped:
		t.Fatal("GracefulStop returned before active request completed")
	default:
	}
	close(release)
	require.NoError(t, <-result)
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
