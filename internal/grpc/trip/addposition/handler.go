package addposition

import (
	"context"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/convert"
)

type Handler struct{ useCase tripUseCase }

func NewHandler(useCase tripUseCase) *Handler { return &Handler{useCase: useCase} }
func (h *Handler) AddPosition(ctx context.Context, request *pb.AddPositionRequest) (*pb.Position, error) {
	id, err := convert.UUID(request.GetTripId(), "trip_id")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	latitude, longitude, err := convert.Coordinates(request.GetCoordinates(), "coordinates")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	if request.GetRecordedAt() == nil {
		return nil, domainerror.ErrorContext(ctx, convert.Invalid("recorded_at", "is required"))
	}
	at, err := convert.Time(request.GetRecordedAt(), "recorded_at")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	position, err := h.useCase.Create(ctx, id, domaintrip.PositionParams{Latitude: latitude, Longitude: longitude, RecordedAt: at})
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	return convert.Position(position), nil
}
