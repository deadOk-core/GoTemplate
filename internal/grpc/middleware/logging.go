package middleware

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
)

type (
	panicContextKey struct{}
	panicContext    struct{ ctx context.Context }
)

func rememberPanicContext(ctx context.Context) {
	if scope, ok := ctx.Value(panicContextKey{}).(*panicContext); ok {
		scope.ctx = ctx
	}
}

func rpcLevel(err error) slog.Level {
	switch status.Code(err) {
	case codes.OK:
		return slog.LevelInfo
	case codes.Internal, codes.Unknown, codes.DataLoss, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return slog.LevelError
	default:
		return slog.LevelWarn
	}
}

func (m *Middleware) logRequest(ctx context.Context, message, method string, started time.Time, err error) {
	attributes := []any{"rpc.method", method, "rpc.grpc.status_code", status.Code(err).String(), "duration_ms", float64(time.Since(started).Microseconds()) / 1000}
	if err != nil {
		attributes = append(attributes, "error", domainerror.Cause(err))
	}
	m.logger.Log(ctx, rpcLevel(err), message, attributes...)
}
