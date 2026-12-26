//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=tripcommands
package tripcommands

import (
	"context"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

type (
	commandCreator interface {
		Create(context.Context, uuid.UUID, domaintrip.CreateParams) (model.CreateCommandResult, error)
	}
	writer interface {
		WriteMessages(context.Context, ...kafka.Message) error
	}
	partitionReader interface {
		FetchMessage(context.Context) (kafka.Message, error)
		Close() error
	}
	group interface {
		Next(context.Context) (*kafka.Generation, error)
		Close() error
	}
)
