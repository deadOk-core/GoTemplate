package create

import (
	"context"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/grpc/domainerror"
	"github.com/deadOk-core/GoTemplate/internal/grpc/trip/convert"
)

type Handler struct{ useCase tripUseCase }

func NewHandler(useCase tripUseCase) *Handler { return &Handler{useCase: useCase} }
func (h *Handler) CreateTrip(ctx context.Context, request *pb.CreateTripRequest) (*pb.Trip, error) {
	if request == nil {
		return nil, domainerror.ErrorContext(ctx, convert.Invalid("request", "is required"))
	}
	userID, err := convert.UUID(request.GetUserId(), "user_id")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	driverID, err := convert.UUID(request.GetDriverId(), "driver_id")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	startLat, startLon, err := convert.Coordinates(request.GetStartPoint(), "start_point")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	endLat, endLon, err := convert.Coordinates(request.GetEndPoint(), "end_point")
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	trip, err := h.useCase.Create(ctx, domaintrip.CreateParams{
		UserID: userID, DriverID: driverID,
		StartLatitude: startLat, StartLongitude: startLon, EndLatitude: endLat, EndLongitude: endLon, Price: request.GetPrice(),
	})
	if err != nil {
		return nil, domainerror.ErrorContext(ctx, err)
	}
	return convert.Trip(trip), nil
}
