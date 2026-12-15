package middleware_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
	"github.com/deadOk-core/GoTemplate/internal/grpc/middleware"
)

func TestServerLoggingUsesStatusLevelAndLogsCauseOnce(t *testing.T) {
	for _, test := range []struct {
		name  string
		code  codes.Code
		level slog.Level
		want  string
	}{
		{"success", codes.OK, slog.LevelInfo, "INFO"},
		{"domain rejection", codes.NotFound, slog.LevelWarn, "WARN"},
		{"unavailable", codes.Unavailable, slog.LevelError, slog.LevelError.String()},
		{"deadline", codes.DeadlineExceeded, slog.LevelError, slog.LevelError.String()},
		{"overloaded", codes.ResourceExhausted, slog.LevelError, slog.LevelError.String()},
		{"internal", codes.Internal, slog.LevelError, slog.LevelError.String()},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: test.level}))
			m, err := middleware.New(logger, noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
			require.NoError(t, err)
			result := status.Error(test.code, "response")
			if test.code == codes.Internal {
				result = domainerror.ErrorContext(t.Context(), errors.New("private database failure"))
			}
			_, err = m.Logging(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: "/service/Method"}, func(context.Context, any) (any, error) { return nil, result })
			require.Equal(t, test.code, status.Code(err))
			decoder := json.NewDecoder(&output)
			var record map[string]any
			require.NoError(t, decoder.Decode(&record))
			require.Equal(t, test.want, record["level"])
			require.Equal(t, test.code.String(), record["rpc.grpc.status_code"])
			require.False(t, decoder.More())
			if test.code == codes.Internal {
				require.Contains(t, record["error"], "private database failure")
				require.NotContains(t, err.Error(), "private database failure")
			}
		})
	}
}
