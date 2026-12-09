package tripcommands

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	metricSDK "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	traceSDK "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

func testProcessor(t *testing.T, creator commandCreator, dlq writer) *Processor {
	t.Helper()
	p, err := NewProcessor(t.Context(), creator, dlq, "trip.commands.v1.dlq", time.Second, slog.New(slog.DiscardHandler), noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	return p
}

func TestProcessAndCommit(t *testing.T) {
	offline := errors.New("offline")
	tests := []struct {
		name                         string
		duplicate, badJSON           bool
		handleErr, dlqErr, commitErr error
		cancel                       bool
		wantResult                   string
	}{
		{name: "success", wantResult: resultOK},
		{name: resultDuplicate, duplicate: true, wantResult: resultDuplicate},
		{name: "busy", handleErr: domaintrip.ErrDriverBusy, wantResult: resultDLQ},
		{name: "database failure", handleErr: offline, wantResult: resultDLQ},
		{name: "query deadline", handleErr: context.DeadlineExceeded, wantResult: resultDLQ},
		{name: "bad JSON", badJSON: true, wantResult: resultDLQ},
		{name: "DLQ unavailable", badJSON: true, dlqErr: offline},
		{name: "commit error", commitErr: offline, wantResult: resultOK},
		{name: "application canceled", cancel: true, handleErr: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			creator, dlq := NewMockcommandCreator(ctrl), NewMockwriter(ctrl)
			message := validMessage(t)
			if tt.badJSON {
				message.Value = []byte("{broken")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := []string{}
			if !tt.badJSON {
				creator.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, _ domaintrip.CreateParams) (model.CreateCommandResult, error) {
					calls = append(calls, "handle")
					if tt.cancel {
						cancel()
					}
					return model.CreateCommandResult{TripID: uuid.New(), Duplicate: tt.duplicate}, tt.handleErr
				})
			}
			if tt.badJSON || (tt.handleErr != nil && !tt.cancel) {
				dlq.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ ...kafka.Message) error {
					calls = append(calls, resultDLQ)
					deadline, ok := ctx.Deadline()
					assert.True(t, ok)
					assert.WithinDuration(t, time.Now().Add(time.Second), deadline, time.Second)
					return tt.dlqErr
				})
			}
			reader := metricSDK.NewManualReader()
			provider := metricSDK.NewMeterProvider(metricSDK.WithReader(reader))
			defer func() { require.NoError(t, provider.Shutdown(context.Background())) }()
			var logs bytes.Buffer
			p, err := NewProcessor(t.Context(), creator, dlq, "trip.commands.v1.dlq", time.Second, slog.New(slog.NewJSONHandler(&logs, nil)), provider.Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
			require.NoError(t, err)
			consumer := &Consumer{processor: p}
			commits := 0
			err = consumer.processAndCommit(ctx, t.Context(), message, func(got kafka.Message) error {
				assert.Equal(t, message, got)
				calls = append(calls, "commit")
				commits++
				return tt.commitErr
			})
			switch {
			case tt.cancel:
				require.ErrorIs(t, err, context.Canceled)
			case tt.dlqErr != nil:
				require.ErrorIs(t, err, tt.dlqErr)
			case tt.commitErr != nil:
				require.ErrorIs(t, err, tt.commitErr)
			default:
				require.NoError(t, err)
			}
			wantCalls := []string{}
			if !tt.badJSON {
				wantCalls = append(wantCalls, "handle")
			}
			if tt.badJSON || (tt.handleErr != nil && !tt.cancel) {
				wantCalls = append(wantCalls, resultDLQ)
			}
			if !tt.cancel && tt.dlqErr == nil {
				wantCalls = append(wantCalls, "commit")
				assert.Equal(t, 1, commits)
			} else {
				assert.Zero(t, commits)
			}
			assert.Equal(t, wantCalls, calls)
			if tt.wantResult == resultDLQ {
				assert.Contains(t, logs.String(), `"level":"ERROR"`)
			}
			var data metricdata.ResourceMetrics
			require.NoError(t, reader.Collect(t.Context(), &data))
			results := map[string]int64{}
			for _, scope := range data.ScopeMetrics {
				for _, m := range scope.Metrics {
					if m.Name == "tripgo.commands.consumed" {
						sum, ok := m.Data.(metricdata.Sum[int64])
						require.True(t, ok)
						for _, point := range sum.DataPoints {
							value, ok := point.Attributes.Value(attribute.Key("result"))
							require.True(t, ok)
							results[value.AsString()] += point.Value
						}
					}
				}
			}
			expected := map[string]int64{resultOK: 0, resultDuplicate: 0, resultDLQ: 0}
			if tt.wantResult != "" {
				expected[tt.wantResult] = 1
			}
			assert.Equal(t, expected, results)
		})
	}
}

func TestDeadLetterPreservesMessage(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator, dlq := NewMockcommandCreator(ctrl), NewMockwriter(ctrl)
	p := testProcessor(t, creator, dlq)
	for _, tc := range []struct {
		cause  error
		reason string
	}{
		{domaintrip.ErrDriverBusy, reasonDriverBusy},
		{invalid(priceField, "bad"), reasonValidation},
		{errInvalidPayload, reasonInvalidPayload},
		{errors.New("storage failed"), reasonProcessing},
	} {
		message := validMessage(t)
		before := append([]kafka.Header(nil), message.Headers...)
		dlq.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, messages ...kafka.Message) error {
			require.Len(t, messages, 1)
			got := messages[0]
			assert.Empty(t, got.Topic)
			assert.Equal(t, message.Key, got.Key)
			assert.Equal(t, message.Value, got.Value)
			assert.Equal(t, before, got.Headers[:len(before)])
			headers := map[string]string{}
			for _, h := range got.Headers {
				headers[h.Key] = string(h.Value)
			}
			assert.Equal(t, tc.reason, headers["dlq.reason"])
			assert.Equal(t, tc.cause.Error(), headers["dlq.error"])
			assert.Equal(t, message.Topic, headers["dlq.original_topic"])
			assert.Equal(t, "2", headers["dlq.original_partition"])
			assert.Equal(t, "42", headers["dlq.original_offset"])
			timestamp, err := time.Parse(time.RFC3339, headers["dlq.occurred_at"])
			require.NoError(t, err)
			assert.WithinDuration(t, time.Now().UTC(), timestamp, time.Second)
			return nil
		})
		require.NoError(t, p.deadLetter(t.Context(), message, tc.cause))
		assert.Equal(t, before, message.Headers)
	}
}

func TestProcessCancellationAndTrace(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator, dlq := NewMockcommandCreator(ctrl), NewMockwriter(ctrl)
	p := testProcessor(t, creator, dlq)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, p.Process(ctx, validMessage(t)), context.Canceled)
	recorder := tracetest.NewSpanRecorder()
	provider := traceSDK.NewTracerProvider(traceSDK.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, provider.Shutdown(context.Background())) }()
	p.tracer = provider.Tracer("test")
	message := validMessage(t)
	message.Headers = append(message.Headers, kafka.Header{Key: "traceparent", Value: []byte("00-11111111111111111111111111111111-2222222222222222-01")})
	creator.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ uuid.UUID, _ domaintrip.CreateParams) (model.CreateCommandResult, error) {
		assert.Equal(t, "11111111111111111111111111111111", trace.SpanContextFromContext(ctx).TraceID().String())
		return model.CreateCommandResult{}, nil
	})
	require.NoError(t, p.Process(t.Context(), message))
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, trace.SpanKindConsumer, spans[0].SpanKind())
	assert.Equal(t, "2222222222222222", spans[0].Parent().SpanID().String())
}
