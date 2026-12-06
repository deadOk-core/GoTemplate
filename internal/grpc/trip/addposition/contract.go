//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=addposition_test
package addposition

import (
	"context"

	"github.com/google/uuid"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

type tripUseCase interface {
	Create(ctx context.Context, tripID uuid.UUID, params domaintrip.PositionParams) (model.TripPosition, error)
}
