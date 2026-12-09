package finish

import (
	"context"

	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/convert"
)

type Handler struct{ useCase tripUseCase }

func NewHandler(useCase tripUseCase) *Handler { return &Handler{useCase: useCase} }
func (h *Handler) FinishTrip(ctx context.Context, request *pb.FinishTripRequest) (*pb.Trip, error) {
	id, err := convert.UUID(request.GetTripId(), "trip_id")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	trip, err := h.useCase.Finish(ctx, id)
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	return convert.Trip(trip), nil
}
