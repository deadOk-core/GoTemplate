package domainerror_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
)

func TestErrorContextPreservesCauseAndSafeStatus(t *testing.T) {
	assert.NoError(t, domainerror.ErrorContext(t.Context(), nil))
	assert.Nil(t, domainerror.Cause(nil))
	cause := errors.New("private repository details")
	err := domainerror.ErrorContext(t.Context(), cause)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.NotContains(t, err.Error(), cause.Error())
	assert.ErrorIs(t, err, cause)
	assert.Equal(t, cause, domainerror.Cause(err))
	missing := domainerror.ErrorContext(t.Context(), domaintrip.ErrTripNotFound)
	assert.Equal(t, codes.NotFound, status.Code(missing))
	assert.ErrorIs(t, missing, domaintrip.ErrTripNotFound)
	original := status.Error(codes.Unavailable, "unavailable")
	assert.Equal(t, original, domainerror.Cause(original))
}
