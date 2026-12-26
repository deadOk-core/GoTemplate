//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=listpositions_test

package listpositions

import (
	"context"

	"github.com/google/uuid"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

type positionUseCase interface {
	List(ctx context.Context, tripID uuid.UUID, filter domaintrip.PositionFilter) ([]model.TripPosition, error)
}
