package push

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/push/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/middleware"
)

type GRPCGateway struct {
	conn    *grpc.ClientConn
	client  pushClient
	timeout time.Duration
}

func NewGRPCGateway(target string, timeout time.Duration, logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*GRPCGateway, error) {
	interceptors, err := middleware.New(logger, meter, tracer)
	if err != nil {
		return nil, err
	}
	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(interceptors.Client))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC client: %w", err)
	}
	return &GRPCGateway{conn: conn, client: pb.NewPushServiceClient(conn), timeout: timeout}, nil
}

func (g *GRPCGateway) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	_, err := g.client.SendPush(ctx, &pb.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: driverID.String(), Kind: pb.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": tripID.String()},
	})
	if err != nil {
		return fmt.Errorf("send position push: %w", err)
	}
	return nil
}
func (g *GRPCGateway) Close() error { return g.conn.Close() }
