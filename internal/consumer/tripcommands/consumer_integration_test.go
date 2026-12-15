//go:build integration

package tripcommands

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"

	"github.com/deadOk-core/GoTemplate/internal/config"
	broker "github.com/deadOk-core/GoTemplate/internal/infra/kafka"
	"github.com/deadOk-core/GoTemplate/internal/infra/postgres/transaction"
	"github.com/deadOk-core/GoTemplate/internal/repository/processedcommands"
	triprepository "github.com/deadOk-core/GoTemplate/internal/repository/trip"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/create"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/createcommand"
)

func offsets(t *testing.T, ctx context.Context, brokers []string, topic string) map[int]int64 {
	t.Helper()
	dialer := &kafka.Dialer{Timeout: 3 * time.Second}
	bootstrap, err := dialer.DialContext(ctx, "tcp", brokers[0])
	require.NoError(t, err)
	deadline, _ := ctx.Deadline()
	require.NoError(t, bootstrap.SetDeadline(deadline))
	partitions, err := bootstrap.ReadPartitions(topic)
	require.NoError(t, err)
	require.NoError(t, bootstrap.Close())
	result := make(map[int]int64, len(partitions))
	for _, partition := range partitions {
		leader, err := dialer.DialLeader(ctx, "tcp", brokers[0], topic, partition.ID)
		require.NoError(t, err)
		require.NoError(t, leader.SetDeadline(deadline))
		offset, err := leader.ReadLastOffset()
		require.NoError(t, err)
		require.NoError(t, leader.Close())
		result[partition.ID] = offset
	}
	require.NotEmpty(t, result)
	return result
}

func driverForPartition(t *testing.T, partition int, numbers []int) uuid.UUID {
	t.Helper()
	for range 1000 {
		id := uuid.New()
		if (&kafka.Hash{}).Balance(kafka.Message{Key: []byte(id.String())}, numbers...) == partition {
			return id
		}
	}
	t.Fatal("cannot find driver for test partition")
	return uuid.Nil
}

func startTestConsumer(t *testing.T, cfg config.BrokerConfig, p *Processor) <-chan int {
	t.Helper()
	c, err := NewConsumer(t.Context(), cfg, p, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	ready := make(chan int, 32)
	factory := c.reader
	c.reader = func(partition int, offset int64) (partitionReader, error) {
		reader, err := factory(partition, offset)
		if err == nil {
			select {
			case ready <- partition:
			default:
			}
		}
		return reader, err
	}
	go c.Run()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), consumerTestBudget(t, cfg))
		defer cancel()
		assert.NoError(t, c.Shutdown(ctx))
	})
	return ready
}

func consumerTestBudget(t *testing.T, cfg config.BrokerConfig) time.Duration {
	t.Helper()
	groupCfg := consumerGroupConfig(cfg)
	require.NoError(t, groupCfg.Validate())
	return groupCfg.RebalanceTimeout + groupCfg.SessionTimeout + 3*groupCfg.Timeout
}

func TestConsumerKafkaPostgresIntegration(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, ignore) })
	cfg := config.BrokerConfig{
		Brokers:          strings.Split(os.Getenv("BROKER_BROKERS"), ","),
		CommandsTopic:    os.Getenv("TRIP_COMMANDS_TOPIC"),
		CommandsDLQTopic: os.Getenv("TRIP_COMMANDS_DLQ_TOPIC"),
		ConsumerGroup:    "lab4-test-" + uuid.NewString(), ConsumerWorkers: 3, RequestTimeout: 3 * time.Second,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*consumerTestBudget(t, cfg))
	defer cancel()
	require.NotEmpty(t, cfg.CommandsTopic)
	require.NotEmpty(t, cfg.CommandsDLQTopic)
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	require.NotEmpty(t, databaseURL)
	poolCfg, err := pgxpool.ParseConfig(databaseURL)
	require.NoError(t, err)
	poolCfg.MaxConns = 3
	poolCfg.MinConns = 0
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	drivers := []uuid.UUID{uuid.New()}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := pool.Exec(cleanupCtx, "DELETE FROM trips WHERE driver_id = ANY($1::uuid[])", drivers)
		assert.NoError(t, err)
	})

	baseline := offsets(t, ctx, cfg.Brokers, cfg.CommandsTopic)
	numbers := make([]int, 0, len(baseline))
	for partition := range baseline {
		numbers = append(numbers, partition)
	}
	sort.Ints(numbers)
	partition := (&kafka.Hash{}).Balance(kafka.Message{Key: []byte(drivers[0].String())}, numbers...)
	drivers = append(drivers, driverForPartition(t, partition, numbers))
	transport := &kafka.Transport{DialTimeout: 3 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)
	client := &kafka.Client{Addr: kafka.TCP(cfg.Brokers...), Transport: transport, Timeout: 3 * time.Second}
	commits := make([]kafka.OffsetCommit, 0, len(baseline))
	for partition, offset := range baseline {
		commits = append(commits, kafka.OffsetCommit{Partition: partition, Offset: offset})
	}
	coordinator, err := client.FindCoordinator(ctx, &kafka.FindCoordinatorRequest{Key: cfg.ConsumerGroup, KeyType: kafka.CoordinatorKeyTypeConsumer})
	require.NoError(t, err)
	require.NoError(t, coordinator.Error)
	coordinatorAddr := kafka.TCP(net.JoinHostPort(coordinator.Coordinator.Host, strconv.Itoa(coordinator.Coordinator.Port)))
	seeded, err := client.OffsetCommit(ctx, &kafka.OffsetCommitRequest{Addr: coordinatorAddr, GroupID: cfg.ConsumerGroup, GenerationID: -1, Topics: map[string][]kafka.OffsetCommit{cfg.CommandsTopic: commits}})
	require.NoError(t, err)
	for _, entry := range seeded.Topics[cfg.CommandsTopic] {
		require.NoError(t, entry.Error)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		response, err := client.DeleteGroups(cleanupCtx, &kafka.DeleteGroupsRequest{Addr: coordinatorAddr, GroupIDs: []string{cfg.ConsumerGroup}})
		if assert.NoError(t, err) {
			assert.NoError(t, response.Errors[cfg.ConsumerGroup])
		}
	})

	dlqBaseline := offsets(t, ctx, cfg.Brokers, cfg.CommandsDLQTopic)
	require.Len(t, dlqBaseline, 1)
	dlqReader := kafka.NewReader(kafka.ReaderConfig{
		Brokers: cfg.Brokers, Topic: cfg.CommandsDLQTopic, Partition: 0,
		Dialer: &kafka.Dialer{Timeout: 3 * time.Second}, MinBytes: 1, MaxBytes: 1e6, MaxWait: time.Second,
	})
	t.Cleanup(func() { assert.NoError(t, dlqReader.Close()) })
	require.NoError(t, dlqReader.SetOffset(dlqBaseline[0]))
	sourceWriter := broker.NewTopicWriter(cfg, cfg.CommandsTopic)
	dlqWriter := broker.NewTopicWriter(cfg, cfg.CommandsDLQTopic)
	t.Cleanup(func() { assert.NoError(t, sourceWriter.Close()); assert.NoError(t, dlqWriter.Close()) })
	commands := processedcommands.NewRepository(pool, 3*time.Second)
	creator := create.NewUseCase(triprepository.NewRepository(pool, 3*time.Second), transaction.NewTransactionManager(pool, 3*time.Second), slog.New(slog.DiscardHandler), noop.Int64Counter{})
	handler := createcommand.NewUseCase(creator, commands)
	processor, err := NewProcessor(t.Context(), handler, dlqWriter, cfg.CommandsDLQTopic, cfg.RequestTimeout, slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	firstBody := validBody()
	firstBody[driverIDField] = drivers[0].String()
	first := messageWithBody(t, firstBody)
	first.Key = []byte(drivers[0].String())
	bad := first
	bad.Value = []byte("{broken-" + uuid.NewString())
	busyBody := validBody()
	busyBody[driverIDField] = drivers[0].String()
	busy := messageWithBody(t, busyBody)
	busy.Key = first.Key
	secondBody := validBody()
	secondBody[driverIDField] = drivers[1].String()
	second := messageWithBody(t, secondBody)
	second.Key = []byte(drivers[1].String())
	messages := []kafka.Message{first, first, bad, busy, second}
	for i := range messages {
		messages[i].Topic = ""
		messages[i].Partition = 0
		messages[i].Offset = 0
	}
	lagReader := broker.NewLagReader(cfg)
	t.Cleanup(lagReader.Close)
	initialLag, err := lagReader.Lag(ctx)
	require.NoError(t, err)
	assert.Zero(t, initialLag)
	require.NoError(t, sourceWriter.WriteMessages(ctx, messages...))
	pendingLag, err := lagReader.Lag(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, len(messages), pendingLag)
	ready := startTestConsumer(t, cfg, processor)
	assigned := map[int]bool{}
	for len(assigned) < len(numbers) {
		select {
		case partition := <-ready:
			assigned[partition] = true
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	firstID := uuid.MustParse(firstBody[commandIDField].(string))
	secondID := uuid.MustParse(secondBody[commandIDField].(string))
	busyID := uuid.MustParse(busyBody[commandIDField].(string))
	require.Eventually(t, func() bool {
		_, foundFirst, errFirst := commands.FindTripID(ctx, firstID)
		_, foundSecond, errSecond := commands.FindTripID(ctx, secondID)
		return errFirst == nil && errSecond == nil && foundFirst && foundSecond
	}, 15*time.Second, 50*time.Millisecond)

	var busyOffset int64
	seen := 0
	for seen < 2 {
		message, err := dlqReader.FetchMessage(ctx)
		require.NoError(t, err)
		var original kafka.Message
		reason := ""
		switch {
		case bytes.Equal(message.Value, bad.Value):
			original = bad
			reason = reasonInvalidPayload
		case bytes.Equal(message.Value, busy.Value):
			original = busy
			reason = reasonDriverBusy
		default:
			continue
		}
		seen++
		assert.Equal(t, original.Key, message.Key)
		assert.Equal(t, original.Headers, message.Headers[:len(original.Headers)])
		headers := map[string]string{}
		for _, header := range message.Headers {
			headers[header.Key] = string(header.Value)
		}
		assert.Equal(t, reason, headers["dlq.reason"])
		assert.NotEmpty(t, headers["dlq.error"])
		assert.Equal(t, cfg.CommandsTopic, headers["dlq.original_topic"])
		assert.Equal(t, strconv.Itoa(partition), headers["dlq.original_partition"])
		offset, err := strconv.ParseInt(headers["dlq.original_offset"], 10, 64)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, offset, baseline[partition])
		if reason == reasonDriverBusy {
			busyOffset = offset
		}
		_, err = time.Parse(time.RFC3339, headers["dlq.occurred_at"])
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool {
		response, err := client.OffsetFetch(ctx, &kafka.OffsetFetchRequest{Addr: coordinatorAddr, GroupID: cfg.ConsumerGroup, Topics: map[string][]int{cfg.CommandsTopic: {partition}}})
		if err != nil || response.Error != nil {
			return false
		}
		values := response.Topics[cfg.CommandsTopic]
		return len(values) == 1 && values[0].Error == nil && values[0].CommittedOffset >= busyOffset+2
	}, 10*time.Second, 50*time.Millisecond)

	require.Eventually(t, func() bool { lag, err := lagReader.Lag(ctx); return err == nil && lag == 0 }, 10*time.Second, 50*time.Millisecond)
	secondReady := startTestConsumer(t, cfg, processor)
	var secondPartition int
	select {
	case secondPartition = <-secondReady:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	thirdDriver := driverForPartition(t, secondPartition, numbers)
	drivers = append(drivers, thirdDriver)
	thirdBody := validBody()
	thirdBody[driverIDField] = thirdDriver.String()
	third := messageWithBody(t, thirdBody)
	third.Key = []byte(thirdDriver.String())
	third.Topic = ""
	thirdID := uuid.MustParse(thirdBody[commandIDField].(string))
	require.NoError(t, sourceWriter.WriteMessages(ctx, third))
	require.Eventually(t, func() bool {
		_, found, err := commands.FindTripID(ctx, thirdID)
		return err == nil && found
	}, 15*time.Second, 50*time.Millisecond)

	var tripCount, historyCount, commandCount int
	require.NoError(t, pool.QueryRow(ctx, `
 SELECT
  (SELECT count(*) FROM trips WHERE driver_id = ANY($1::uuid[])),
  (SELECT count(*) FROM trip_status_history h JOIN trips t ON t.id=h.trip_id WHERE t.driver_id=ANY($1::uuid[])),
  (SELECT count(*) FROM processed_commands c JOIN trips t ON t.id=c.trip_id WHERE t.driver_id=ANY($1::uuid[]))
 `, drivers).Scan(&tripCount, &historyCount, &commandCount))
	assert.Equal(t, 3, tripCount)
	assert.Equal(t, 3, historyCount)
	assert.Equal(t, 3, commandCount)
	_, found, err := commands.FindTripID(ctx, busyID)
	require.NoError(t, err)
	assert.False(t, found)
}
