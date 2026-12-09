package tripcompleted

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/deadOk-core/GoTemplate/internal/model"
)

const EventType = "trip.completed"

type TripCompletedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}
type Publisher struct {
	writer    writer
	topic     string
	timeout   time.Duration
	logger    *slog.Logger
	tracer    trace.Tracer
	published metric.Int64Counter
	duration  metric.Float64Histogram
}

func NewPublisher(ctx context.Context, writer writer, topic string, timeout time.Duration, logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*Publisher, error) {
	published, err := meter.Int64Counter("tripgo.events.published", metric.WithUnit("{event}"))
	if err != nil {
		return nil, fmt.Errorf("create published events metric: %w", err)
	}
	for _, result := range []string{"ok", "error"} {
		published.Add(ctx, 0, metric.WithAttributes(attribute.String("event_type", EventType), attribute.String("result", result)))
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(0.05, 0.1, 0.3, 0.8, 1, 2, 5))
	if err != nil {
		return nil, fmt.Errorf("create publish duration metric: %w", err)
	}
	return &Publisher{writer: writer, topic: topic, timeout: timeout, logger: logger, tracer: tracer, published: published, duration: duration}, nil
}

func (p *Publisher) PublishCompleted(ctx context.Context, trip model.Trip) (err error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	destination := attribute.String("messaging.destination.name", p.topic)
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(destination))
	defer span.End()
	started := time.Now()
	defer func() {
		result := "ok"
		if err != nil {
			result = "error"
			span.RecordError(err)
			span.SetStatus(codes.Error, "publish failed")
			p.logger.ErrorContext(ctx, "publish trip completed failed", "trip_id", trip.ID.String(), "error", err)
		}
		p.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", EventType), attribute.String("result", result)))
		p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(destination))
	}()
	if trip.FinishedAt == nil {
		return fmt.Errorf("completed trip has no finished_at")
	}
	event := TripCompletedEvent{
		EventID: uuid.New(), EventType: EventType, TripID: trip.ID, UserID: trip.UserID, DriverID: trip.DriverID, Price: trip.Price,
		StartedAt: trip.StartedAt.UTC(), FinishedAt: trip.FinishedAt.UTC(), OccurredAt: time.Now().UTC(),
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode trip completed event: %w", err)
	}
	headers := []kafka.Header{
		{Key: "event_type", Value: []byte(EventType)},
		{Key: "event_id", Value: []byte(event.EventID.String())},
		{Key: "content-type", Value: []byte("application/json")},
	}
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	for key, value := range carrier {
		headers = append(headers, kafka.Header{Key: key, Value: []byte(value)})
	}
	if err := p.writer.WriteMessages(ctx, kafka.Message{Key: []byte(trip.ID.String()), Value: payload, Headers: headers}); err != nil {
		return fmt.Errorf("publish trip completed event: %w", err)
	}
	return nil
}
