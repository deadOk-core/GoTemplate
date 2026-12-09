//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=watchpositions
package watchpositions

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

type tripGetter interface {
	GetByID(context.Context, uuid.UUID) (model.Trip, error)
}
