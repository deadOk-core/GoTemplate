//go:generate go tool mockgen -source=stream_contract_test.go -destination=stream_mocks_test.go -package=grpc_test
package grpc_test

import (
	"context"

	"github.com/google/uuid"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

type positionCreator interface {
	Create(context.Context, uuid.UUID, domaintrip.PositionParams) (model.TripPosition, error)
}
type tripFinisher interface {
	Finish(context.Context, uuid.UUID) (model.Trip, error)
}
type watchTripGetter interface {
	GetByID(context.Context, uuid.UUID) (model.Trip, error)
}

var (
	_ positionCreator = (*MockpositionCreator)(nil)
	_ tripFinisher    = (*MocktripFinisher)(nil)
	_ watchTripGetter = (*MockwatchTripGetter)(nil)
)
