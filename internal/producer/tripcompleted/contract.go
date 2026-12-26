//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=tripcompleted_test
package tripcompleted

import (
	"context"

	"github.com/segmentio/kafka-go"
)

type writer interface {
	WriteMessages(context.Context, ...kafka.Message) error
}
