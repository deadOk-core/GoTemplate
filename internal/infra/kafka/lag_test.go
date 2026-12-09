package kafka

import (
	"context"
	"errors"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

func TestLagGroupOffsets(t *testing.T) {
	for _, tc := range []struct {
		name      string
		positions []int64
		want      int64
	}{
		{"backlog", []int64{8, 12, -1}, 53},
		{"caught up", []int64{10, 20, 50}, 0},
		{"retention", []int64{0, 20, 50}, 5},
		{"commit advanced after snapshot", []int64{12, 21, 51}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewMocklagClient(gomock.NewController(t))
			reader := &LagReader{client: client, topic: testCommandsTopic, group: testGroup, timeout: time.Second}
			client.EXPECT().Metadata(gomock.Any(), &kafkago.MetadataRequest{Topics: []string{reader.topic}}).DoAndReturn(func(ctx context.Context, _ *kafkago.MetadataRequest) (*kafkago.MetadataResponse, error) {
				deadline, ok := ctx.Deadline()
				assert.True(t, ok)
				assert.LessOrEqual(t, time.Until(deadline), time.Second)
				return &kafkago.MetadataResponse{Topics: []kafkago.Topic{{Name: reader.topic, Partitions: []kafkago.Partition{{ID: 0}, {ID: 1}, {ID: 2}}}}}, nil
			})
			client.EXPECT().ListOffsets(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *kafkago.ListOffsetsRequest) (*kafkago.ListOffsetsResponse, error) {
				require.Len(t, request.Topics[reader.topic], 6)
				return &kafkago.ListOffsetsResponse{Topics: map[string][]kafkago.PartitionOffsets{reader.topic: {
					{Partition: 0, FirstOffset: 5, LastOffset: 10}, {Partition: 1, FirstOffset: 0, LastOffset: 20}, {Partition: 2, FirstOffset: 7, LastOffset: 50},
				}}}, nil
			})
			client.EXPECT().FindCoordinator(gomock.Any(), &kafkago.FindCoordinatorRequest{Key: reader.group}).Return(&kafkago.FindCoordinatorResponse{Coordinator: &kafkago.FindCoordinatorResponseCoordinator{Host: "broker", Port: 9092}}, nil)
			client.EXPECT().OffsetFetch(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *kafkago.OffsetFetchRequest) (*kafkago.OffsetFetchResponse, error) {
				assert.Equal(t, reader.group, request.GroupID)
				assert.Equal(t, kafkago.TCP("broker:9092"), request.Addr)
				assert.Equal(t, []int{0, 1, 2}, request.Topics[reader.topic])
				return &kafkago.OffsetFetchResponse{Topics: map[string][]kafkago.OffsetFetchPartition{reader.topic: {
					{Partition: 0, CommittedOffset: tc.positions[0]}, {Partition: 1, CommittedOffset: tc.positions[1]}, {Partition: 2, CommittedOffset: tc.positions[2]},
				}}}, nil
			})
			actual, err := reader.Lag(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.want, actual)
		})
	}
	cfg := config.BrokerConfig{Brokers: []string{"localhost:9092"}, CommandsTopic: testCommandsTopic, ConsumerGroup: testGroup, RequestTimeout: time.Second}
	reader := NewLagReader(cfg)
	reader.Close()
}

func TestLagFailures(t *testing.T) {
	offline := errors.New("offline")
	for _, stage := range []string{"metadata", "topic", "partition", "empty", "bounds", "coordinator", "coordinator response", "missing coordinator", "fetch", testGroup, "committed partition", "bounds partition", "missing bounds", "missing position"} {
		t.Run(stage, func(t *testing.T) {
			client := NewMocklagClient(gomock.NewController(t))
			reader := &LagReader{client: client, topic: testCommandsTopic, group: testGroup, timeout: time.Second}
			metadata := &kafkago.MetadataResponse{Topics: []kafkago.Topic{{Name: reader.topic, Partitions: []kafkago.Partition{{ID: 0}}}}}
			bounds := &kafkago.ListOffsetsResponse{Topics: map[string][]kafkago.PartitionOffsets{reader.topic: {{Partition: 0, FirstOffset: 0, LastOffset: 1}}}}
			coordinator := &kafkago.FindCoordinatorResponse{Coordinator: &kafkago.FindCoordinatorResponseCoordinator{Host: "broker", Port: 9092}}
			positions := &kafkago.OffsetFetchResponse{Topics: map[string][]kafkago.OffsetFetchPartition{reader.topic: {{Partition: 0, CommittedOffset: 0}}}}
			var metaErr, boundsErr, coordinatorErr, fetchErr error
			switch stage {
			case "metadata":
				metaErr = offline
			case "topic":
				metadata.Topics[0].Error = offline
			case "partition":
				metadata.Topics[0].Partitions[0].Error = offline
			case "empty":
				metadata.Topics = nil
			case "bounds":
				boundsErr = offline
			case "coordinator":
				coordinatorErr = offline
			case "coordinator response":
				coordinator.Error = offline
			case "missing coordinator":
				coordinator.Coordinator = nil
			case "fetch":
				fetchErr = offline
			case testGroup:
				positions.Error = offline
			case "committed partition":
				positions.Topics[reader.topic][0].Error = offline
			case "bounds partition":
				bounds.Topics[reader.topic][0].Error = offline
			case "missing bounds":
				bounds.Topics = nil
			case "missing position":
				positions.Topics = nil
			}
			client.EXPECT().Metadata(gomock.Any(), gomock.Any()).Return(metadata, metaErr).AnyTimes()
			client.EXPECT().ListOffsets(gomock.Any(), gomock.Any()).Return(bounds, boundsErr).AnyTimes()
			client.EXPECT().FindCoordinator(gomock.Any(), gomock.Any()).Return(coordinator, coordinatorErr).AnyTimes()
			client.EXPECT().OffsetFetch(gomock.Any(), gomock.Any()).Return(positions, fetchErr).AnyTimes()
			_, err := reader.Lag(t.Context())
			require.Error(t, err)
		})
	}
}

const testCommandsTopic = "commands"

const testGroup = "group"
