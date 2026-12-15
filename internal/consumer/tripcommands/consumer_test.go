package tripcommands

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/deadOk-core/GoTemplate/internal/config"
	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func TestPartitionOrderAndFailures(t *testing.T) {
	offline := errors.New("offline")
	for _, name := range []string{badThenGoodCase, dlqFailsCase, commitFailsCase, fetchFailsCase} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			reader := NewMockpartitionReader(ctrl)
			creator, dlq := NewMockcommandCreator(ctrl), NewMockwriter(ctrl)
			c := &Consumer{processor: testProcessor(t, creator, dlq), slots: make(chan struct{}, 1)}
			ctx := t.Context()
			if name == fetchFailsCase {
				reader.EXPECT().FetchMessage(ctx).Return(kafka.Message{}, offline)
				require.ErrorIs(t, c.consumePartition(ctx, ctx, reader, func(kafka.Message) error { t.Fatal("unexpected commit"); return nil }), offline)
				return
			}
			first := validMessage(t)
			first.Value = []byte("{")
			second := validMessage(t)
			second.Offset = first.Offset + 1
			calls := []string{}
			reader.EXPECT().FetchMessage(ctx).DoAndReturn(func(context.Context) (kafka.Message, error) { calls = append(calls, fetchFirstCall); return first, nil })
			dlq.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, ...kafka.Message) error {
				calls = append(calls, resultDLQ)
				if name == dlqFailsCase {
					return offline
				}
				return nil
			})
			if name == badThenGoodCase {
				reader.EXPECT().FetchMessage(ctx).DoAndReturn(func(context.Context) (kafka.Message, error) {
					assert.Equal(t, []string{fetchFirstCall, resultDLQ, commitFirstCall}, calls)
					calls = append(calls, fetchSecondCall)
					return second, nil
				})
				creator.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return(model.CreateCommandResult{}, nil)
				reader.EXPECT().FetchMessage(ctx).Return(kafka.Message{}, io.EOF)
			}
			err := c.consumePartition(ctx, ctx, reader, func(message kafka.Message) error {
				if message.Offset == first.Offset {
					calls = append(calls, commitFirstCall)
				} else {
					calls = append(calls, commitSecondCall)
				}
				if name == commitFailsCase {
					return offline
				}
				return nil
			})
			switch name {
			case badThenGoodCase:
				require.ErrorIs(t, err, io.EOF)
				assert.Equal(t, []string{fetchFirstCall, resultDLQ, commitFirstCall, fetchSecondCall, commitSecondCall}, calls)
			case dlqFailsCase:
				require.ErrorIs(t, err, offline)
				assert.Equal(t, []string{fetchFirstCall, resultDLQ}, calls)
			case commitFailsCase:
				require.ErrorIs(t, err, offline)
				assert.Equal(t, []string{fetchFirstCall, resultDLQ, commitFirstCall}, calls)
			}
		})
	}
}

func TestPartitionDrainAndGenerationCancellation(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	defer goleak.VerifyNone(t, ignore)
	for _, abort := range []bool{false, true} {
		t.Run(map[bool]string{false: "drain current", true: "generation revoked"}[abort], func(t *testing.T) {
			ctrl := gomock.NewController(t)
			creator, dlq, reader := NewMockcommandCreator(ctrl), NewMockwriter(ctrl), NewMockpartitionReader(ctrl)
			c := &Consumer{processor: testProcessor(t, creator, dlq), slots: make(chan struct{}, 1)}
			work, cancelWork := context.WithCancel(t.Context())
			defer cancelWork()
			fetch, cancelFetch := context.WithCancel(work)
			defer cancelFetch()
			entered, release := make(chan struct{}), make(chan struct{})
			reader.EXPECT().FetchMessage(fetch).Return(validMessage(t), nil)
			creator.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ uuid.UUID, _ domaintrip.CreateParams) (model.CreateCommandResult, error) {
				close(entered)
				<-release
				if abort {
					return model.CreateCommandResult{}, ctx.Err()
				}
				assert.NoError(t, ctx.Err())
				return model.CreateCommandResult{}, nil
			})
			committed := make(chan struct{}, 1)
			done := make(chan error, 1)
			go func() {
				done <- c.consumePartition(work, fetch, reader, func(kafka.Message) error { committed <- struct{}{}; return nil })
			}()
			<-entered
			cancelFetch()
			if abort {
				cancelWork()
			}
			select {
			case err := <-done:
				t.Fatalf("current command was not drained: %v", err)
			default:
			}
			close(release)
			err := <-done
			if abort {
				require.ErrorIs(t, err, context.Canceled)
				assert.Empty(t, committed)
			} else {
				require.NoError(t, err)
				assert.Len(t, committed, 1)
			}
		})
	}
}

func TestIndependentPartitions(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	defer goleak.VerifyNone(t, ignore)
	ctrl := gomock.NewController(t)
	creator, dlq := NewMockcommandCreator(ctrl), NewMockwriter(ctrl)
	c := &Consumer{processor: testProcessor(t, creator, dlq), slots: make(chan struct{}, 2)}
	slow := validMessage(t)
	slow.Partition = 0
	fast := validMessage(t)
	fast.Partition = 1
	slowID, _, err := decode(slow.Value)
	require.NoError(t, err)
	entered, release := make(chan struct{}), make(chan struct{})
	creator.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, id uuid.UUID, _ domaintrip.CreateParams) (model.CreateCommandResult, error) {
		if id == slowID {
			close(entered)
			<-release
		}
		return model.CreateCommandResult{}, nil
	})
	readers := []*MockpartitionReader{NewMockpartitionReader(ctrl), NewMockpartitionReader(ctrl)}
	for i, message := range []kafka.Message{slow, fast} {
		gomock.InOrder(
			readers[i].EXPECT().FetchMessage(t.Context()).Return(message, nil),
			readers[i].EXPECT().FetchMessage(t.Context()).Return(kafka.Message{}, io.EOF),
		)
	}
	done := make(chan error, 2)
	fastCommitted := make(chan struct{})
	go func() {
		done <- c.consumePartition(t.Context(), t.Context(), readers[0], func(kafka.Message) error { return nil })
	}()
	<-entered
	go func() {
		done <- c.consumePartition(t.Context(), t.Context(), readers[1], func(kafka.Message) error { close(fastCommitted); return nil })
	}()
	<-fastCommitted
	close(release)
	for range 2 {
		require.ErrorIs(t, <-done, io.EOF)
	}
}

func TestRunRecoversGroupAndShutsDown(t *testing.T) {
	ignore := goleak.IgnoreCurrent()
	defer goleak.VerifyNone(t, ignore)
	ctrl := gomock.NewController(t)
	group := NewMockgroup(ctrl)
	c := newConsumer(t.Context(), group, nil, slog.New(slog.DiscardHandler), "commands", 1)
	entered := make(chan struct{})
	gomock.InOrder(
		group.EXPECT().Next(c.intake).Return(nil, errors.New("broker unavailable")),
		group.EXPECT().Next(c.intake).Return(&kafka.Generation{Assignments: map[string][]kafka.PartitionAssignment{}}, nil),
		group.EXPECT().Next(c.intake).DoAndReturn(func(ctx context.Context) (*kafka.Generation, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}),
		group.EXPECT().Close().Return(nil),
	)
	go c.Run()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.NoError(t, c.Shutdown(ctx))
	require.NoError(t, c.Shutdown(ctx))
}

func TestShutdownDeadline(t *testing.T) {
	c := newConsumer(t.Context(), nil, nil, slog.New(slog.DiscardHandler), "commands", 1)
	defer c.abort()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, c.Shutdown(ctx), context.Canceled)
	require.ErrorIs(t, c.work.Err(), context.Canceled)
}

func TestConsumerConfig(t *testing.T) {
	_, err := NewConsumer(t.Context(), config.BrokerConfig{}, nil, slog.New(slog.DiscardHandler))
	require.Error(t, err)
	_, err = NewConsumer(t.Context(), config.BrokerConfig{ConsumerWorkers: 1}, nil, slog.New(slog.DiscardHandler))
	require.Error(t, err)
}
