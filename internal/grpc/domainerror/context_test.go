package domainerror_test

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
)

func TestErrorContextLogsInternalOnce(t *testing.T) {
	var log bytes.Buffer
	ctx := domainerror.WithLogger(t.Context(), slog.New(slog.NewJSONHandler(&log, nil)))
	assert.NoError(t, domainerror.ErrorContext(ctx, nil))
	assert.Equal(t, codes.NotFound, status.Code(domainerror.ErrorContext(ctx, domaintrip.ErrTripNotFound)))
	assert.Empty(t, log.String())
	err := domainerror.ErrorContext(ctx, errors.New("repository failure"))
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.NotContains(t, err.Error(), "repository failure")
	assert.Equal(t, 1, strings.Count(log.String(), "gRPC operation failed"))
	assert.Contains(t, log.String(), "repository failure")
	assert.Equal(t, codes.Internal, status.Code(domainerror.ErrorContext(t.Context(), errors.New("unobserved"))))
}
