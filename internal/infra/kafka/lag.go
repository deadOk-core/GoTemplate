package kafka

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	kafkago "github.com/segmentio/kafka-go"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

type LagReader struct {
	client    lagClient
	transport *kafkago.Transport
	topic     string
	group     string
	timeout   time.Duration
}

func NewLagReader(cfg config.BrokerConfig) *LagReader {
	transport := &kafkago.Transport{DialTimeout: cfg.RequestTimeout}
	client := &kafkago.Client{Addr: kafkago.TCP(cfg.Brokers...), Transport: transport, Timeout: cfg.RequestTimeout}
	return &LagReader{client: client, transport: transport, topic: cfg.CommandsTopic, group: cfg.ConsumerGroup, timeout: cfg.RequestTimeout}
}
func (r *LagReader) Close() { r.transport.CloseIdleConnections() }

func (r *LagReader) Lag(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	metadata, err := r.client.Metadata(ctx, &kafkago.MetadataRequest{Topics: []string{r.topic}})
	if err != nil {
		return 0, fmt.Errorf("read lag metadata: %w", err)
	}
	var partitions []int
	var requests []kafkago.OffsetRequest
	for _, topic := range metadata.Topics {
		if topic.Name != r.topic {
			continue
		}
		if topic.Error != nil {
			return 0, fmt.Errorf("read lag topic: %w", topic.Error)
		}
		for _, partition := range topic.Partitions {
			if partition.Error != nil {
				return 0, fmt.Errorf("read lag partition: %w", partition.Error)
			}
			partitions = append(partitions, partition.ID)
			requests = append(requests, kafkago.FirstOffsetOf(partition.ID), kafkago.LastOffsetOf(partition.ID))
		}
	}
	if len(partitions) == 0 {
		return 0, fmt.Errorf("lag topic has no partitions")
	}
	offsets, err := r.client.ListOffsets(ctx, &kafkago.ListOffsetsRequest{Topics: map[string][]kafkago.OffsetRequest{r.topic: requests}})
	if err != nil {
		return 0, fmt.Errorf("read lag bounds: %w", err)
	}
	coordinator, err := r.client.FindCoordinator(ctx, &kafkago.FindCoordinatorRequest{Key: r.group, KeyType: kafkago.CoordinatorKeyTypeConsumer})
	if err != nil {
		return 0, fmt.Errorf("find lag coordinator: %w", err)
	}
	if coordinator.Error != nil {
		return 0, fmt.Errorf("find lag coordinator: %w", coordinator.Error)
	}
	if coordinator.Coordinator == nil {
		return 0, fmt.Errorf("lag coordinator is missing")
	}
	address := kafkago.TCP(net.JoinHostPort(coordinator.Coordinator.Host, strconv.Itoa(coordinator.Coordinator.Port)))
	committed, err := r.client.OffsetFetch(ctx, &kafkago.OffsetFetchRequest{Addr: address, GroupID: r.group, Topics: map[string][]int{r.topic: partitions}})
	if err != nil {
		return 0, fmt.Errorf("read lag committed offsets: %w", err)
	}
	if committed.Error != nil {
		return 0, fmt.Errorf("read lag group: %w", committed.Error)
	}
	positions := make(map[int]int64, len(partitions))
	for _, partition := range committed.Topics[r.topic] {
		if partition.Error != nil {
			return 0, fmt.Errorf("read lag committed partition: %w", partition.Error)
		}
		positions[partition.Partition] = partition.CommittedOffset
	}
	bounds := make(map[int]kafkago.PartitionOffsets, len(partitions))
	for _, partition := range offsets.Topics[r.topic] {
		if partition.Error != nil {
			return 0, fmt.Errorf("read lag partition bounds: %w", partition.Error)
		}
		bounds[partition.Partition] = partition
	}
	var lag int64
	for _, partition := range partitions {
		bound, foundBound := bounds[partition]
		position, foundPosition := positions[partition]
		if !foundBound || !foundPosition || bound.FirstOffset < 0 || bound.LastOffset < bound.FirstOffset {
			return 0, fmt.Errorf("lag offsets are incomplete for partition %d", partition)
		}
		position = max(position, bound.FirstOffset)
		lag += max(int64(0), bound.LastOffset-position)
	}
	return lag, nil
}
