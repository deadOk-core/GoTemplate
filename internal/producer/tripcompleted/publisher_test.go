package tripcompleted_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	apitrace "go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"

	"github.com/deadOk-core/GoTemplate/internal/model"
	"github.com/deadOk-core/GoTemplate/internal/producer/tripcompleted"
)

const (
	topic          = "trip.events.v1"
	timeoutFailure = "timeout"
)

const writerFailure = "writer"

func TestPublisherContractAndTrace(t *testing.T) {
	writer := NewMockwriter(gomock.NewController(t))
	reader := metric.NewManualReader()
	meters := metric.NewMeterProvider(metric.WithReader(reader))
	defer func() { require.NoError(t, meters.Shutdown(t.Context())) }()
	recorder := tracetest.NewSpanRecorder()
	traces := trace.NewTracerProvider(trace.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, traces.Shutdown(t.Context())) }()
	var log bytes.Buffer
	publisher, err := tripcompleted.NewPublisher(t.Context(), writer, topic, time.Second, slog.New(slog.NewJSONHandler(&log, nil)), meters.Meter("test"), traces.Tracer("test"))
	require.NoError(t, err)
	started := time.Date(2026, 12, 6, 12, 0, 0, 0, time.FixedZone("local", 5*60*60))
	finished := started.Add(time.Minute)
	trip := model.Trip{ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: 1450, StartedAt: started, FinishedAt: &finished}
	var eventID uuid.UUID
	before := time.Now()
	writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, messages ...kafka.Message) error {
		require.Len(t, messages, 1)
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		assert.LessOrEqual(t, time.Until(deadline), time.Second)
		message := messages[0]
		assert.Equal(t, trip.ID.String(), string(message.Key))
		headers := propagation.MapCarrier{}
		for _, header := range message.Headers {
			headers.Set(header.Key, string(header.Value))
		}
		assert.Equal(t, "trip.completed", headers.Get("event_type"))
		assert.Equal(t, "application/json", headers.Get("content-type"))
		var event tripcompleted.TripCompletedEvent
		require.NoError(t, json.Unmarshal(message.Value, &event))
		eventID = event.EventID
		assert.NotEqual(t, uuid.Nil, eventID)
		assert.Equal(t, eventID.String(), headers.Get("event_id"))
		assert.Equal(t, "trip.completed", event.EventType)
		assert.Equal(t, trip.ID, event.TripID)
		assert.Equal(t, trip.UserID, event.UserID)
		assert.Equal(t, trip.DriverID, event.DriverID)
		assert.Equal(t, trip.Price, event.Price)
		assert.True(t, event.StartedAt.Equal(started))
		assert.True(t, event.FinishedAt.Equal(finished))
		assert.Equal(t, time.UTC, event.StartedAt.Location())
		assert.Equal(t, time.UTC, event.FinishedAt.Location())
		assert.False(t, event.OccurredAt.Before(before))
		var fields map[string]any
		require.NoError(t, json.Unmarshal(message.Value, &fields))
		assert.Len(t, fields, 9)
		assert.Empty(t, fields["trace_id"])
		localContext := apitrace.SpanContextFromContext(ctx)
		remoteContext := apitrace.SpanContextFromContext(propagation.TraceContext{}.Extract(t.Context(), headers))
		assert.Equal(t, localContext.TraceID(), remoteContext.TraceID())
		assert.Equal(t, localContext.SpanID(), remoteContext.SpanID())
		assert.True(t, remoteContext.IsRemote())
		return nil
	})
	require.NoError(t, publisher.PublishCompleted(t.Context(), trip))
	assert.NotEqual(t, uuid.Nil, eventID)
	assert.Empty(t, log.String())
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, "publish", spans[0].Name())
	assert.Equal(t, apitrace.SpanKindProducer, spans[0].SpanKind())
	checkMetrics(t, reader, "ok")
}

func TestPublisherErrorsAreLoggedAndMeasured(t *testing.T) {
	brokerErr := errors.New("broker unavailable")
	for _, failure := range []string{writerFailure, "missing finished_at", "encoding", timeoutFailure} {
		t.Run(failure, func(t *testing.T) {
			writer := NewMockwriter(gomock.NewController(t))
			reader := metric.NewManualReader()
			meters := metric.NewMeterProvider(metric.WithReader(reader))
			defer func() { require.NoError(t, meters.Shutdown(t.Context())) }()
			traces := trace.NewTracerProvider()
			defer func() { require.NoError(t, traces.Shutdown(t.Context())) }()
			var log bytes.Buffer
			timeout := time.Second
			if failure == timeoutFailure {
				timeout = time.Millisecond
			}
			publisher, err := tripcompleted.NewPublisher(t.Context(), writer, topic, timeout, slog.New(slog.NewJSONHandler(&log, nil)), meters.Meter("test"), traces.Tracer("test"))
			require.NoError(t, err)
			finished := time.Now().UTC()
			trip := model.Trip{ID: uuid.New(), StartedAt: finished.Add(-time.Minute), FinishedAt: &finished}
			switch failure {
			case writerFailure:
				writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).Return(brokerErr)
			case "missing finished_at":
				trip.FinishedAt = nil
			case "encoding":
				trip.StartedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
			case timeoutFailure:
				writer.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ ...kafka.Message) error { <-ctx.Done(); return ctx.Err() })
			}
			err = publisher.PublishCompleted(t.Context(), trip)
			require.Error(t, err)
			if failure == writerFailure {
				assert.ErrorIs(t, err, brokerErr)
			}
			if failure == timeoutFailure {
				assert.ErrorIs(t, err, context.DeadlineExceeded)
			}
			var entry map[string]any
			require.NoError(t, json.Unmarshal(bytes.TrimSpace(log.Bytes()), &entry))
			assert.Equal(t, "ERROR", entry["level"])
			assert.Equal(t, trip.ID.String(), entry["trip_id"])
			checkMetrics(t, reader, "error")
		})
	}
}

func checkMetrics(t *testing.T, reader *metric.ManualReader, result string) {
	t.Helper()
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &data))
	found := map[string]bool{}
	for _, scope := range data.ScopeMetrics {
		for _, measurement := range scope.Metrics {
			switch measurement.Name {
			case "tripgo.events.published":
				sum, ok := measurement.Data.(metricdata.Sum[int64])
				require.True(t, ok)
				require.Len(t, sum.DataPoints, 2)
				counts := map[string]int64{}
				for _, point := range sum.DataPoints {
					value, ok := point.Attributes.Value(attribute.Key("result"))
					require.True(t, ok)
					counts[value.AsString()] = point.Value
					eventType, ok := point.Attributes.Value(attribute.Key("event_type"))
					require.True(t, ok)
					assert.Equal(t, "trip.completed", eventType.AsString())
				}
				expected := map[string]int64{"ok": 0, "error": 0}
				expected[result] = 1
				assert.Equal(t, expected, counts)
				found[measurement.Name] = true
			case "messaging.publish.duration":
				histogram, ok := measurement.Data.(metricdata.Histogram[float64])
				require.True(t, ok)
				require.Len(t, histogram.DataPoints, 1)
				assert.Equal(t, uint64(1), histogram.DataPoints[0].Count)
				destination, ok := histogram.DataPoints[0].Attributes.Value(attribute.Key("messaging.destination.name"))
				require.True(t, ok)
				assert.Equal(t, topic, destination.AsString())
				found[measurement.Name] = true
			}
		}
	}
	assert.Len(t, found, 2)
}
