package domainerror_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
)

func TestError(t *testing.T) {
	tests := []struct {
		err  error
		code codes.Code
	}{
		{nil, codes.OK},
		{&domaintrip.ValidationError{Field: "field", Message: "invalid"}, codes.InvalidArgument},
		{domaintrip.ErrTripNotFound, codes.NotFound},
		{domaintrip.ErrTripCompleted, codes.FailedPrecondition},
		{domaintrip.ErrDriverBusy, codes.AlreadyExists},
		{errors.New("password=secret"), codes.Internal},
	}
	for _, tt := range tests {
		err := tt.err
		if err != nil {
			err = fmt.Errorf("repository: %w", err)
		}
		mapped := domainerror.Error(err)
		assert.Equal(t, tt.code, status.Code(mapped))
		if tt.code == codes.Internal {
			assert.Equal(t, "internal server error", status.Convert(mapped).Message())
		}
	}
}
