package listpositions_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/timestamppb"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	handler "github.com/deadOk-core/GoTemplate/internal/grpc/trip/listpositions"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func TestListPositionsFilters(t *testing.T) {
	id := uuid.New()
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	positions := []model.TripPosition{
		{ID: 1, TripID: id, PositionParams: domaintrip.PositionParams{RecordedAt: at}},
		{ID: 2, TripID: id, PositionParams: domaintrip.PositionParams{RecordedAt: at.Add(time.Second)}},
		{ID: 3, TripID: id, PositionParams: domaintrip.PositionParams{RecordedAt: at.Add(2 * time.Second)}},
	}
	tests := []struct {
		name     string
		from, to *timestamppb.Timestamp
		limit    int32
		ids      []int64
	}{
		{"all", nil, nil, 0, []int64{1, 2, 3}},
		{"from inclusive", timestamppb.New(at.Add(time.Second)), nil, 0, []int64{2, 3}},
		{"to inclusive", nil, timestamppb.New(at.Add(time.Second)), 0, []int64{1, 2}},
		{"range and limit", timestamppb.New(at.Add(time.Second)), timestamppb.New(at.Add(2 * time.Second)), 1, []int64{2}},
		{"empty", timestamppb.New(at.Add(time.Hour)), nil, 0, []int64{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useCase := NewMocktripUseCase(gomock.NewController(t))
			useCase.EXPECT().List(t.Context(), id).Return(positions, nil)
			response, err := handler.NewHandler(useCase).ListPositions(t.Context(), &pb.ListPositionsRequest{TripId: id.String(), From: tt.from, To: tt.to, Limit: tt.limit})
			require.NoError(t, err)
			ids := make([]int64, 0, len(response.GetPositions()))
			for _, position := range response.GetPositions() {
				ids = append(ids, position.GetId())
			}
			assert.Equal(t, tt.ids, ids)
		})
	}
}
