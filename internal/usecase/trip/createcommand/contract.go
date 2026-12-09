//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=createcommand_test
package createcommand

import (
	"context"

	"github.com/google/uuid"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

type tripCreator interface {
	CreateWithRecord(context.Context, domaintrip.CreateParams, func(context.Context, model.Trip) error) (model.Trip, error)
}
type commandRepository interface {
	FindTripID(context.Context, uuid.UUID) (uuid.UUID, bool, error)
	Save(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}
