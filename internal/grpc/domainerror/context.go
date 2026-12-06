package domainerror

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type loggerKey struct{}

func WithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, logger)
}

func ErrorContext(ctx context.Context, err error) error {
	mapped := Error(err)
	if status.Code(mapped) == codes.Internal {
		if logger, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok {
			logger.ErrorContext(ctx, "gRPC operation failed", "error", err)
		}
	}
	return mapped
}
