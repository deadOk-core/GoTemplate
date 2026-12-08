package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
)

type Processor struct {
	creator         commandCreator
	dlq             writer
	timeout         time.Duration
	dlqTopic        string
	publishDuration metric.Float64Histogram
	logger          *slog.Logger
	tracer          trace.Tracer
	consumed        metric.Int64Counter
}

func NewProcessor(creator commandCreator, dlq writer, dlqTopic string, timeout time.Duration, logger *slog.Logger, meter metric.Meter, tracer trace.Tracer) (*Processor, error) {
	consumed, err := meter.Int64Counter("tripgo.commands.consumed", metric.WithUnit("{command}"))
	if err != nil {
		return nil, fmt.Errorf("create commands consumed metric: %w", err)
	}
	for _, result := range []string{resultOK, resultDuplicate, resultDLQ} {
		consumed.Add(context.Background(), 0, metric.WithAttributes(attribute.String("result", result)))
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(0.05, 0.1, 0.3, 0.8, 1, 2, 5))
	if err != nil {
		return nil, fmt.Errorf("create DLQ publish duration metric: %w", err)
	}
	return &Processor{dlqTopic: dlqTopic, publishDuration: duration, creator: creator, dlq: dlq, timeout: timeout, logger: logger, tracer: tracer, consumed: consumed}, nil
}

func (p *Processor) Process(ctx context.Context, message kafka.Message) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	carrier := propagation.MapCarrier{}
	for _, header := range message.Headers {
		carrier.Set(header.Key, string(header.Value))
	}
	ctx = propagation.TraceContext{}.Extract(ctx, carrier)
	ctx, span := p.tracer.Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(
		attribute.String("messaging.destination.name", message.Topic), attribute.Int("messaging.kafka.partition", message.Partition), attribute.Int64("messaging.kafka.offset", message.Offset),
	))
	defer span.End()
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "consume failed")
		}
	}()
	commandID, params, handleErr := decode(message.Value)
	result := resultOK
	if handleErr == nil {
		created, createErr := p.creator.Create(ctx, commandID, params)
		handleErr = createErr
		if created.Duplicate {
			result = resultDuplicate
		}
	}
	if handleErr != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		span.RecordError(handleErr)
		span.SetStatus(codes.Error, "command rejected")
		if err := p.deadLetter(ctx, message, handleErr); err != nil {
			return err
		}
		result = resultDLQ
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return nil
}

func (p *Processor) deadLetter(ctx context.Context, message kafka.Message, cause error) error {
	reason := reasonProcessing
	var validation *domaintrip.ValidationError
	switch {
	case errors.Is(cause, errInvalidPayload):
		reason = reasonInvalidPayload
	case errors.As(cause, &validation):
		reason = reasonValidation
	case errors.Is(cause, domaintrip.ErrDriverBusy):
		reason = reasonDriverBusy
	}
	headers := append([]kafka.Header(nil), message.Headers...)
	headers = append(headers,
		kafka.Header{Key: "dlq.reason", Value: []byte(reason)},
		kafka.Header{Key: "dlq.error", Value: []byte(cause.Error())},
		kafka.Header{Key: "dlq.original_topic", Value: []byte(message.Topic)},
		kafka.Header{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(message.Partition))},
		kafka.Header{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(message.Offset, 10))},
		kafka.Header{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339))},
	)
	destination := attribute.String("messaging.destination.name", p.dlqTopic)
	ctx, publishSpan := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(destination))
	defer publishSpan.End()
	started := time.Now()
	defer func() {
		p.publishDuration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(destination))
	}()
	writeCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	err := p.dlq.WriteMessages(writeCtx, kafka.Message{Key: message.Key, Value: message.Value, Headers: headers, Time: message.Time})
	if err != nil {
		publishSpan.RecordError(err)
		publishSpan.SetStatus(codes.Error, "DLQ publish failed")
		p.logger.ErrorContext(ctx, "send command to DLQ failed", "topic", message.Topic, "partition", message.Partition, "offset", message.Offset, "reason", reason, "command_error", cause, "error", err)
		return fmt.Errorf("write command to DLQ: %w", err)
	}
	p.logger.ErrorContext(ctx, "command sent to DLQ", "topic", message.Topic, "partition", message.Partition, "offset", message.Offset, "reason", reason, "error", cause)
	return nil
}

const (
	resultDLQ            = "dlq"
	reasonDriverBusy     = "driver_busy"
	reasonInvalidPayload = "invalid_payload"
	reasonValidation     = "validation_error"
	reasonProcessing     = "processing_error"
	resultOK             = "ok"
	resultDuplicate      = "duplicate"
)
