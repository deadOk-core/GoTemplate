package grpc

import (
	"context"
	"log/slog"
	"net"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/middleware"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/addposition"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/create"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/finish"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/get"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/listpositions"
)

type Server struct {
	pb.UnimplementedTripServiceServer
	engine   *grpclib.Server
	health   *health.Server
	creator  *create.Handler
	getter   *get.Handler
	finisher *finish.Handler
	adder    *addposition.Handler
	lister   *listpositions.Handler
}

func NewServer(creator *create.Handler, getter *get.Handler, finisher *finish.Handler, adder *addposition.Handler, lister *listpositions.Handler, logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*Server, error) {
	interceptors, err := middleware.New(logger, meter, tracer)
	if err != nil {
		return nil, err
	}
	engine := grpclib.NewServer(grpclib.ChainUnaryInterceptor(interceptors.Tracing, interceptors.Logging, interceptors.Metrics, interceptors.Recover))
	server := &Server{engine: engine, health: health.NewServer(), creator: creator, getter: getter, finisher: finisher, adder: adder, lister: lister}
	pb.RegisterTripServiceServer(engine, server)
	healthpb.RegisterHealthServer(engine, server.health)
	server.health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	server.health.SetServingStatus(pb.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	reflection.Register(engine)
	return server, nil
}
func (s *Server) Serve(listener net.Listener) error { return s.engine.Serve(listener) }
func (s *Server) GracefulStop()                     { s.health.Shutdown(); s.engine.GracefulStop() }
func (s *Server) CreateTrip(ctx context.Context, req *pb.CreateTripRequest) (*pb.Trip, error) {
	return s.creator.CreateTrip(ctx, req)
}

func (s *Server) GetTrip(ctx context.Context, req *pb.GetTripRequest) (*pb.Trip, error) {
	return s.getter.GetTrip(ctx, req)
}

func (s *Server) FinishTrip(ctx context.Context, req *pb.FinishTripRequest) (*pb.Trip, error) {
	return s.finisher.FinishTrip(ctx, req)
}

func (s *Server) AddPosition(ctx context.Context, req *pb.AddPositionRequest) (*pb.Position, error) {
	return s.adder.AddPosition(ctx, req)
}

func (s *Server) ListPositions(ctx context.Context, req *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	return s.lister.ListPositions(ctx, req)
}
