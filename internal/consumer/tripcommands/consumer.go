package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/segmentio/kafka-go"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

type Consumer struct {
	group     group
	reader    func(int, int64) (partitionReader, error)
	processor *Processor
	logger    *slog.Logger
	topic     string
	slots     chan struct{}
	intake    context.Context
	stop      context.CancelFunc
	work      context.Context
	abort     context.CancelFunc
	done      chan struct{}
	workers   sync.WaitGroup
}

func NewConsumer(ctx context.Context, cfg config.BrokerConfig, processor *Processor, logger *slog.Logger) (*Consumer, error) {
	if cfg.ConsumerWorkers < 1 {
		return nil, fmt.Errorf("consumer workers must be positive")
	}
	group, err := kafka.NewConsumerGroup(consumerGroupConfig(cfg))
	if err != nil {
		return nil, fmt.Errorf("create command consumer group: %w", err)
	}
	c := newConsumer(ctx, group, processor, logger, cfg.CommandsTopic, cfg.ConsumerWorkers)
	c.reader = func(partition int, offset int64) (partitionReader, error) {
		reader := kafka.NewReader(kafka.ReaderConfig{
			Brokers: cfg.Brokers, Topic: cfg.CommandsTopic, Partition: partition,
			Dialer: &kafka.Dialer{Timeout: cfg.RequestTimeout}, MinBytes: 1, MaxBytes: 1e6, MaxWait: cfg.RequestTimeout, QueueCapacity: 1,
		})
		if err := reader.SetOffset(offset); err != nil {
			return nil, errors.Join(err, reader.Close())
		}
		return reader, nil
	}
	return c, nil
}

func consumerGroupConfig(cfg config.BrokerConfig) kafka.ConsumerGroupConfig {
	return kafka.ConsumerGroupConfig{
		ID: cfg.ConsumerGroup, Brokers: cfg.Brokers, Topics: []string{cfg.CommandsTopic},
		Dialer: &kafka.Dialer{Timeout: cfg.RequestTimeout}, Timeout: cfg.RequestTimeout,
		StartOffset: kafka.FirstOffset,
	}
}

func newConsumer(ctx context.Context, group group, processor *Processor, logger *slog.Logger, topic string, workers int) *Consumer {
	intake, stop := context.WithCancel(ctx)
	work, abort := context.WithCancel(context.WithoutCancel(ctx))
	return &Consumer{group: group, processor: processor, logger: logger, topic: topic, slots: make(chan struct{}, workers), intake: intake, stop: stop, work: work, abort: abort, done: make(chan struct{})}
}

func (c *Consumer) Run() {
	c.logger.Info("command consumer started", "topic", c.topic)
	defer close(c.done)
	defer c.logger.Info("command consumer stopped", "topic", c.topic)
	defer c.abort()
	defer func() {
		if err := c.group.Close(); err != nil {
			c.logger.Error("close command consumer group", "error", err)
		}
	}()
	for {
		generation, err := c.group.Next(c.intake)
		if c.intake.Err() != nil {
			c.workers.Wait()
			return
		}
		if err != nil {
			c.logger.Warn("join command consumer group failed", "error", err)
			continue
		}
		c.startGeneration(generation)
	}
}

func (c *Consumer) startGeneration(generation *kafka.Generation) {
	assignments := generation.Assignments[c.topic]
	if len(assignments) == 0 {
		return
	}
	c.workers.Add(1)
	generation.Start(func(ctx context.Context) {
		defer c.workers.Done()
		generationCtx, cancel := context.WithCancel(c.work)
		defer cancel()
		stopGeneration := context.AfterFunc(ctx, cancel)
		defer stopGeneration()
		var drained sync.WaitGroup
		drained.Add(len(assignments))
		for _, assignment := range assignments {
			go func() {
				defer drained.Done()
				c.logger.Info("command partition started", "topic", c.topic, "partition", assignment.ID)
				defer c.logger.Info("command partition stopped", "topic", c.topic, "partition", assignment.ID)
				fetchCtx, stopFetch := context.WithCancel(generationCtx)
				defer stopFetch()
				stopIntake := context.AfterFunc(c.intake, stopFetch)
				defer stopIntake()
				reader, err := c.reader(assignment.ID, assignment.Offset)
				if err == nil {
					err = c.consumePartition(generationCtx, fetchCtx, reader, func(message kafka.Message) error {
						return generation.CommitOffsets(map[string]map[int]int64{message.Topic: {message.Partition: message.Offset + 1}})
					})
					err = errors.Join(err, reader.Close())
				}
				if err != nil && generationCtx.Err() == nil {
					c.logPartitionFailure(generationCtx, assignment.ID, err)
					cancel()
				}
			}()
		}
		drained.Wait()
	})
}

func (c *Consumer) consumePartition(ctx, fetchCtx context.Context, reader partitionReader, commit func(kafka.Message) error) error {
	for {
		if fetchCtx.Err() != nil {
			return nil
		}
		message, err := reader.FetchMessage(fetchCtx)
		if err != nil {
			if fetchCtx.Err() != nil {
				return nil
			}
			return fmt.Errorf("fetch command: %w", err)
		}
		select {
		case c.slots <- struct{}{}:
		case <-fetchCtx.Done():
			return nil
		}
		err = c.processAndCommit(ctx, fetchCtx, message, commit)
		<-c.slots
		if err != nil {
			return err
		}
	}
}

func (c *Consumer) processAndCommit(ctx, fetchCtx context.Context, message kafka.Message, commit func(kafka.Message) error) error {
	if fetchCtx.Err() != nil {
		return nil
	}
	if err := c.processor.Process(ctx, message); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := commit(message); err != nil {
		return fmt.Errorf("commit command offset: %w", err)
	}
	return nil
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	c.stop()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.abort()
		return ctx.Err()
	}
}
