package listpositions

import (
	"context"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/convert"
)

type Handler struct{ useCase tripUseCase }

func NewHandler(useCase tripUseCase) *Handler { return &Handler{useCase: useCase} }
func (h *Handler) ListPositions(ctx context.Context, request *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	id, err := convert.UUID(request.GetTripId(), "trip_id")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	from, err := convert.Time(request.GetFrom(), "from")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	to, err := convert.Time(request.GetTo(), "to")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	if request.GetFrom() != nil && request.GetTo() != nil && from.After(to) {
		return nil, domainerror.ErrorContext(ctx, convert.Invalid("from", "must not be after to"))
	}
	if request.GetLimit() < 0 {
		return nil, domainerror.ErrorContext(ctx, convert.Invalid("limit", "must not be negative"))
	}
	positions, err := h.useCase.List(ctx, id)
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	result := &pb.ListPositionsResponse{Positions: make([]*pb.Position, 0, len(positions))}
	for _, position := range positions {
		if request.GetFrom() != nil && position.RecordedAt.Before(from) {
			continue
		}
		if request.GetTo() != nil && position.RecordedAt.After(to) {
			continue
		}
		result.Positions = append(result.Positions, convert.Position(position))
		if request.GetLimit() > 0 && len(result.GetPositions()) >= int(request.GetLimit()) {
			break
		}
	}
	return result, nil
}
