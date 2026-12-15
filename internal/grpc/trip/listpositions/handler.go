package listpositions

import (
	"context"

	"github.com/samber/lo"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/convert"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

type Handler struct{ useCase tripUseCase }

func NewHandler(useCase tripUseCase) *Handler { return &Handler{useCase: useCase} }
func (h *Handler) ListPositions(ctx context.Context, request *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	id, err := convert.UUID(request.GetTripId(), "trip_id")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	filter, err := convert.PositionFilter(request)
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	positions, err := h.useCase.List(ctx, id, filter)
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	return &pb.ListPositionsResponse{Positions: lo.Map(positions, func(position model.TripPosition, _ int) *pb.Position { return convert.Position(position) })}, nil
}
