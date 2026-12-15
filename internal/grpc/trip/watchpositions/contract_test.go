//go:generate go tool mockgen -source=contract_test.go -destination=mocks_test.go -package=watchpositions_test
package watchpositions_test

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	pb "github.com/deadOk-core/GoTemplate/internal/generated/trip/v1"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

var (
	_ tripGetter      = (*MocktripGetter)(nil)
	_ positionCreator = (*MockpositionCreator)(nil)
	_ positionStream  = (*MockpositionStream)(nil)
	_ tripFinisher    = (*MocktripFinisher)(nil)
)

type (
	tripGetter interface {
		GetByID(context.Context, uuid.UUID) (model.Trip, error)
	}
	positionCreator interface {
		Create(context.Context, uuid.UUID, domaintrip.PositionParams) (model.TripPosition, error)
	}
	tripFinisher interface {
		Finish(context.Context, uuid.UUID) (model.Trip, error)
	}
	positionStream interface {
		grpc.ServerStream
		Send(*pb.Position) error
	}
)
