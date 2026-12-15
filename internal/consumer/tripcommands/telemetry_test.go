package tripcommands

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/mock/gomock"
)

func TestDLQPublishTelemetry(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "confirmed", true: "failed"}[failed], func(t *testing.T) {
			reader := sdkmetric.NewManualReader()
			meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			defer func() { require.NoError(t, meters.Shutdown(context.Background())) }()
			recorder := tracetest.NewSpanRecorder()
			traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			defer func() { require.NoError(t, traces.Shutdown(context.Background())) }()
			ctrl := gomock.NewController(t)
			dlq := NewMockwriter(ctrl)
			offline := errors.New("offline")
			dlq.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, _ ...kafka.Message) error {
				assert.True(t, trace.SpanContextFromContext(ctx).IsValid())
				if failed {
					return offline
				}
				return nil
			})
			const destination = "trip.commands.v1.dlq"
			p, err := NewProcessor(t.Context(), NewMockcommandCreator(ctrl), dlq, destination, time.Second, slog.New(slog.DiscardHandler), meters.Meter("test"), traces.Tracer("test"))
			require.NoError(t, err)
			err = p.deadLetter(t.Context(), validMessage(t), errInvalidPayload)
			if failed {
				require.ErrorIs(t, err, offline)
			} else {
				require.NoError(t, err)
			}
			var data metricdata.ResourceMetrics
			require.NoError(t, reader.Collect(t.Context(), &data))
			found := false
			for _, scope := range data.ScopeMetrics {
				for _, measurement := range scope.Metrics {
					if measurement.Name == "messaging.publish.duration" {
						assert.Equal(t, "s", measurement.Unit)
						histogram, ok := measurement.Data.(metricdata.Histogram[float64])
						require.True(t, ok)
						require.Len(t, histogram.DataPoints, 1)
						point := histogram.DataPoints[0]
						assert.EqualValues(t, 1, point.Count)
						value, ok := point.Attributes.Value(attribute.Key("messaging.destination.name"))
						require.True(t, ok)
						assert.Equal(t, destination, value.AsString())
						found = true
					}
				}
			}
			assert.True(t, found)
			spans := recorder.Ended()
			require.Len(t, spans, 1)
			assert.Equal(t, "publish", spans[0].Name())
			assert.Equal(t, trace.SpanKindProducer, spans[0].SpanKind())
			if failed {
				assert.Equal(t, codes.Error, spans[0].Status().Code)
			}
		})
	}
}
