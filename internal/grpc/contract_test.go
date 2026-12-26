//go:generate go tool mockgen -source=contract_test.go -destination=mocks_test.go -package=grpc_test
package grpc_test

import (
	"context"

	"github.com/google/uuid"

	"github.com/deadOk-core/GoTemplate/internal/model"
)

type tripGetter interface {
	GetByID(context.Context, uuid.UUID) (model.Trip, error)
}
