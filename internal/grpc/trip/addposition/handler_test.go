package addposition_test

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
	"google.golang.org/protobuf/types/known/timestamppb"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	handler "github.com/deadOk-core/GoTemplate/internal/grpc/trip/addposition"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func TestAddPosition(t *testing.T) {
	id := uuid.New()

	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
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
			useCase.EXPECT().Create(ctx, id, domaintrip.PositionParams{Latitude: 55, Longitude: 37, RecordedAt: at}).Return(model.TripPosition{ID: 7, TripID: id, PositionParams: domaintrip.PositionParams{Latitude: 55, Longitude: 37, RecordedAt: at}}, expectedError)
			response, err := handler.NewHandler(useCase).AddPosition(ctx, &pb.AddPositionRequest{TripId: id.String(), Coordinates: &pb.Coordinates{Latitude: 55, Longitude: 37}, RecordedAt: timestamppb.New(at)})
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
			assert.Equal(t, int64(7), response.GetId())
			assert.Equal(t, id.String(), response.GetTripId())
			assert.Equal(t, float64(55), response.GetCoordinates().GetLatitude())
			assert.Equal(t, float64(37), response.GetCoordinates().GetLongitude())
			assert.True(t, at.Equal(response.GetRecordedAt().AsTime()))
		})
	}
}

func TestAddPositionRejectsMalformedRequests(t *testing.T) {
	id := uuid.New()

	requests := []*pb.AddPositionRequest{nil, {}, {TripId: "bad"}, {TripId: id.String()}, {TripId: id.String(), Coordinates: &pb.Coordinates{}}, {TripId: id.String(), Coordinates: &pb.Coordinates{}, RecordedAt: &timestamppb.Timestamp{Nanos: -1}}}
	for _, request := range requests {
		useCase := NewMocktripUseCase(gomock.NewController(t))
		response, err := handler.NewHandler(useCase).AddPosition(t.Context(), request)
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
		assert.Nil(t, response)
	}
}
