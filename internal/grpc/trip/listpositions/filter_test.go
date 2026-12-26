package listpositions_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/timestamppb"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	handler "github.com/deadOk-core/GoTemplate/internal/grpc/trip/listpositions"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func TestListPositionsPassesFilterToUseCase(t *testing.T) {
	id := uuid.New()
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	end := at.Add(time.Second)
	epoch := time.Unix(0, 0).UTC()
	for _, test := range []struct {
		name     string
		from, to *time.Time
		limit    int32
	}{
		{"all", nil, nil, 0}, {"from", &at, nil, 0}, {"to", nil, &end, 0}, {"range and limit", &at, &end, 1}, {"explicit epoch", &epoch, nil, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := &pb.ListPositionsRequest{TripId: id.String(), Limit: test.limit}
			if test.from != nil {
				request.From = timestamppb.New(*test.from)
			}
			if test.to != nil {
				request.To = timestamppb.New(*test.to)
			}
			filter := domaintrip.PositionFilter{From: test.from, To: test.to, Limit: test.limit}
			useCase := NewMocktripUseCase(gomock.NewController(t))
			points := []model.TripPosition{{ID: 7, TripID: id, PositionParams: domaintrip.PositionParams{RecordedAt: at}}}
			useCase.EXPECT().List(t.Context(), id, filter).Return(points, nil)
			response, err := handler.NewHandler(useCase).ListPositions(t.Context(), request)
			require.NoError(t, err)
			require.Len(t, response.GetPositions(), 1)
			require.Equal(t, int64(7), response.GetPositions()[0].GetId())
		})
	}
}
