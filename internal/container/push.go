package container

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"

	"github.com/deadOk-core/GoTemplate/internal/config"
	"github.com/deadOk-core/GoTemplate/internal/gateway/push"
)

type positionPush interface {
	RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
}

func newPushGateway(cfg config.PushConfig, logger *slog.Logger) (positionPush, func() error, error) {
	if cfg.Transport == "http" {
		gateway := push.NewGateway(cfg.HTTPURL, cfg.RequestTimeout)
		return gateway, func() error { gateway.CloseIdleConnections(); return nil }, nil
	}
	gateway, err := push.NewGRPCGateway(cfg.GRPCAddr, cfg.RequestTimeout, logger, otel.Meter("trip-service/grpc"), otel.Tracer("trip-service/grpc"))
	if err != nil {
		return nil, nil, err
	}
	return gateway, gateway.Close, nil
}
