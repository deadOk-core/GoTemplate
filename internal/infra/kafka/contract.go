//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=kafka

package kafka

import (
	"context"

	kafkago "github.com/segmentio/kafka-go"
)

type lagClient interface {
	Metadata(context.Context, *kafkago.MetadataRequest) (*kafkago.MetadataResponse, error)
	ListOffsets(context.Context, *kafkago.ListOffsetsRequest) (*kafkago.ListOffsetsResponse, error)
	FindCoordinator(context.Context, *kafkago.FindCoordinatorRequest) (*kafkago.FindCoordinatorResponse, error)
	OffsetFetch(context.Context, *kafkago.OffsetFetchRequest) (*kafkago.OffsetFetchResponse, error)
}
