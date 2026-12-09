//go:build integration

package tripcompleted_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"

	"github.com/deadOk-core/GoTemplate/internal/config"
	broker "github.com/deadOk-core/GoTemplate/internal/infra/kafka"
	"github.com/deadOk-core/GoTemplate/internal/model"
	"github.com/deadOk-core/GoTemplate/internal/producer/tripcompleted"
)

func TestPublisherKafkaIntegration(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	defer goleak.VerifyNone(t, ignore)
	brokersRaw := os.Getenv(brokerBrokersEnvName)
	topicName := os.Getenv(eventsTopicEnvName)
	require.NotEmpty(t, brokersRaw)
	require.NotEmpty(t, topicName)
	brokers := strings.Split(brokersRaw, ",")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dialer := &kafka.Dialer{Timeout: time.Second}
	bootstrap, err := dialer.DialContext(ctx, "tcp", brokers[0])
	require.NoError(t, err)
	deadline, _ := ctx.Deadline()
	require.NoError(t, bootstrap.SetDeadline(deadline))
	partitions, err := bootstrap.ReadPartitions(topicName)
	require.NoError(t, err)
	require.NoError(t, bootstrap.Close())
	numbers := make([]int, 0, len(partitions))
	for _, partition := range partitions {
		numbers = append(numbers, partition.ID)
	}
	sort.Ints(numbers)
	require.NotEmpty(t, numbers)
	tripID := uuid.New()
	message := kafka.Message{Key: []byte(tripID.String())}
	partition := (&kafka.Hash{}).Balance(message, numbers...)
	leader, err := dialer.DialLeader(ctx, "tcp", brokers[0], topicName, partition)
	require.NoError(t, err)
	require.NoError(t, leader.SetDeadline(deadline))
	offset, err := leader.ReadLastOffset()
	require.NoError(t, err)
	require.NoError(t, leader.Close())
	reader := kafka.NewReader(kafka.ReaderConfig{Brokers: brokers, Topic: topicName, Partition: partition, Dialer: dialer, MinBytes: 1, MaxBytes: 1e6, MaxWait: time.Millisecond * 100})
	defer func() { require.NoError(t, reader.Close()) }()
	require.NoError(t, reader.SetOffset(offset))
	writer := broker.NewWriter(config.BrokerConfig{Brokers: brokers, EventsTopic: topicName, RequestTimeout: 3 * time.Second})
	defer func() { require.NoError(t, writer.Close()) }()
	publisher, err := tripcompleted.NewPublisher(t.Context(), writer, topicName, 3*time.Second, slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	finished := time.Now().UTC()
	trip := model.Trip{ID: tripID, UserID: uuid.New(), DriverID: uuid.New(), Price: 1450, StartedAt: finished.Add(-time.Minute), FinishedAt: &finished}
	require.NoError(t, publisher.PublishCompleted(ctx, trip))
	for {
		message, err = reader.FetchMessage(ctx)
		require.NoError(t, err)
		if string(message.Key) == tripID.String() {
			break
		}
	}
	var event tripcompleted.TripCompletedEvent
	require.NoError(t, json.Unmarshal(message.Value, &event))
	assert.Equal(t, tripID, event.TripID)
	assert.Equal(t, trip.Price, event.Price)
	assert.Equal(t, "trip.completed", event.EventType)
	headers := map[string]string{}
	for _, header := range message.Headers {
		headers[header.Key] = string(header.Value)
	}
	assert.Equal(t, event.EventID.String(), headers["event_id"])
	assert.Equal(t, event.EventType, headers["event_type"])
	assert.Equal(t, "application/json", headers["content-type"])
}

const (
	brokerBrokersEnvName = "BROKER_BROKERS"
	eventsTopicEnvName   = "TRIP_EVENTS_TOPIC"
)
