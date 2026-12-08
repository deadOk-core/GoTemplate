package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/metric"
)

func RegisterConsumerLag(reader consumerLagReader, meter metric.Meter) error {
	gauge, err := meter.Int64ObservableGauge("tripgo.consumer.lag", metric.WithUnit("{message}"))
	if err != nil {
		return fmt.Errorf("create consumer lag metric: %w", err)
	}
	_, err = meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		lag, err := reader.Lag(ctx)
		if err != nil {
			return fmt.Errorf("observe consumer lag: %w", err)
		}
		observer.ObserveInt64(gauge, lag)
		return nil
	}, gauge)
	if err != nil {
		return fmt.Errorf("register consumer lag observer: %w", err)
	}
	return nil
}
