package finish_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	handler "github.com/deadOk-core/GoTemplate/internal/grpc/trip/finish"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func TestFinishTrip(t *testing.T) {
	id := uuid.New()
	userID, driverID := uuid.New(), uuid.New()
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	finishedAt := at.Add(time.Minute)
	tests := []struct {
		name string
		err  error
		code codes.Code
	}{
		{"success", nil, codes.OK},
		{"validation", &domaintrip.ValidationError{Field: "price", Message: "must not be negative"}, codes.InvalidArgument},
		{"not found", domaintrip.ErrTripNotFound, codes.NotFound},
		{"completed", domaintrip.ErrTripCompleted, codes.FailedPrecondition},
		{"driver busy", domaintrip.ErrDriverBusy, codes.AlreadyExists},
		{"internal", errors.New("private SQL details"), codes.Internal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			useCase := NewMocktripUseCase(gomock.NewController(t))
			expectedError := tt.err
			if expectedError != nil {
				expectedError = fmt.Errorf("usecase: %w", expectedError)
			}
			useCase.EXPECT().Finish(ctx, id).Return(model.Trip{ID: id, UserID: userID, DriverID: driverID, Status: domaintrip.StatusCompleted, Price: 1500, StartedAt: at, FinishedAt: &finishedAt}, expectedError)
			response, err := handler.NewHandler(useCase).FinishTrip(ctx, &pb.FinishTripRequest{TripId: id.String()})
			assert.Equal(t, tt.code, status.Code(err))
			if tt.err != nil {
				assert.Nil(t, response)
				if tt.code == codes.Internal {
					assert.NotContains(t, err.Error(), "private SQL details")
				}
				return
			}
			require.NoError(t, err)
			require.NotNil(t, response)
			assert.Equal(t, id.String(), response.GetId())
			assert.Equal(t, userID.String(), response.GetUserId())
			assert.Equal(t, driverID.String(), response.GetDriverId())
			assert.Equal(t, int64(1500), response.GetPrice())
			assert.Equal(t, pb.TripStatus_TRIP_STATUS_COMPLETED, response.GetStatus())
			assert.True(t, at.Equal(response.GetStartedAt().AsTime()))
			require.NotNil(t, response.GetStartPoint())
			require.NotNil(t, response.GetEndPoint())
			require.NotNil(t, response.GetFinishedAt())
			assert.True(t, finishedAt.Equal(response.GetFinishedAt().AsTime()))
			assert.Nil(t, response.GetLastPositionAt())
		})
	}
}

func TestFinishTripRejectsMalformedRequests(t *testing.T) {
	requests := []*pb.FinishTripRequest{nil, {}, {TripId: "bad"}, {TripId: uuid.Nil.String()}}
	for _, request := range requests {
		useCase := NewMocktripUseCase(gomock.NewController(t))
		response, err := handler.NewHandler(useCase).FinishTrip(t.Context(), request)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
		assert.Nil(t, response)
	}
}
