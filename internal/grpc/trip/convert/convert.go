package convert

import (
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func Invalid(field, message string) error {
	return &domaintrip.ValidationError{Field: field, Message: message}
}

func UUID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, Invalid(field, "must be a non-zero UUID")
	}
	return id, nil
}

func Time(value *timestamppb.Timestamp, field string) (time.Time, error) {
	if value == nil {
		return time.Time{}, nil
	}
	if err := value.CheckValid(); err != nil {
		return time.Time{}, Invalid(field, "invalid timestamp")
	}
	return value.AsTime(), nil
}

func timestamp(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return timestamppb.New(value.UTC())
}

func optionalTime(value *timestamppb.Timestamp, field string) (*time.Time, error) {
	if value == nil {
		return nil, nil
	}
	parsed, err := Time(value, field)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func Coordinates(value *pb.Coordinates, field string) (float64, float64, error) {
	if value == nil {
		return 0, 0, Invalid(field, "is required")
	}
	return value.GetLatitude(), value.GetLongitude(), nil
}

func Trip(value model.Trip) *pb.Trip {
	status := pb.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch value.Status {
	case domaintrip.StatusActive:
		status = pb.TripStatus_TRIP_STATUS_ACTIVE
	case domaintrip.StatusCompleted:
		status = pb.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &pb.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		StartPoint: &pb.Coordinates{Latitude: value.StartLatitude, Longitude: value.StartLongitude},
		EndPoint:   &pb.Coordinates{Latitude: value.EndLatitude, Longitude: value.EndLongitude},
		Price:      value.Price, Status: status, StartedAt: timestamppb.New(value.StartedAt.UTC()),
		FinishedAt: timestamp(value.FinishedAt), LastPositionAt: timestamp(value.LastPositionAt),
	}
}

func TripModel(value *pb.Trip) (model.Trip, error) {
	if value == nil {
		return model.Trip{}, nil
	}
	var result model.Trip
	var err error
	if result.ID, err = UUID(value.GetId(), "id"); err != nil {
		return model.Trip{}, err
	}
	if result.UserID, err = UUID(value.GetUserId(), "user_id"); err != nil {
		return model.Trip{}, err
	}
	if result.DriverID, err = UUID(value.GetDriverId(), "driver_id"); err != nil {
		return model.Trip{}, err
	}
	result.StartLatitude, result.StartLongitude, err = Coordinates(value.GetStartPoint(), "start_point")
	if err != nil {
		return model.Trip{}, err
	}
	result.EndLatitude, result.EndLongitude, err = Coordinates(value.GetEndPoint(), "end_point")
	if err != nil {
		return model.Trip{}, err
	}
	result.Price = value.GetPrice()
	switch value.GetStatus() {
	case pb.TripStatus_TRIP_STATUS_UNSPECIFIED:
	case pb.TripStatus_TRIP_STATUS_ACTIVE:
		result.Status = domaintrip.StatusActive
	case pb.TripStatus_TRIP_STATUS_COMPLETED:
		result.Status = domaintrip.StatusCompleted
	default:
		return model.Trip{}, Invalid("status", "unknown trip status")
	}
	if result.StartedAt, err = Time(value.GetStartedAt(), "started_at"); err != nil {
		return model.Trip{}, err
	}
	if result.FinishedAt, err = optionalTime(value.GetFinishedAt(), "finished_at"); err != nil {
		return model.Trip{}, err
	}
	if result.LastPositionAt, err = optionalTime(value.GetLastPositionAt(), "last_position_at"); err != nil {
		return model.Trip{}, err
	}
	return result, nil
}

func Position(value model.TripPosition) *pb.Position {
	return &pb.Position{
		Id: value.ID, TripId: value.TripID.String(),
		Coordinates: &pb.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude},
		RecordedAt:  timestamppb.New(value.RecordedAt.UTC()),
	}
}

func PositionModel(value *pb.Position) (model.TripPosition, error) {
	if value == nil {
		return model.TripPosition{}, nil
	}
	id, err := UUID(value.GetTripId(), "trip_id")
	if err != nil {
		return model.TripPosition{}, err
	}
	latitude, longitude, err := Coordinates(value.GetCoordinates(), "coordinates")
	if err != nil {
		return model.TripPosition{}, err
	}
	at, err := Time(value.GetRecordedAt(), "recorded_at")
	if err != nil {
		return model.TripPosition{}, err
	}
	return model.TripPosition{ID: value.GetId(), TripID: id, PositionParams: domaintrip.PositionParams{Latitude: latitude, Longitude: longitude, RecordedAt: at}}, nil
}
