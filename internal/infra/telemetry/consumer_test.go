package telemetry_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/mock/gomock"

	"github.com/deadOk-core/GoTemplate/internal/infra/telemetry"
)

func TestConsumerLagGauge(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { require.NoError(t, meters.Shutdown(context.Background())) })
	source := NewMockconsumerLagReader(gomock.NewController(t))
	require.NoError(t, telemetry.RegisterConsumerLag(source, meters.Meter("test")))
	for _, lag := range []int64{12, 3, 0} {
		source.EXPECT().Lag(gomock.Any()).Return(lag, nil)
		var data metricdata.ResourceMetrics
		require.NoError(t, reader.Collect(t.Context(), &data))
		require.Len(t, data.ScopeMetrics, 1)
		require.Len(t, data.ScopeMetrics[0].Metrics, 1)
		measured := data.ScopeMetrics[0].Metrics[0]
		assert.Equal(t, "tripgo.consumer.lag", measured.Name)
		assert.Equal(t, "{message}", measured.Unit)
		gauge, ok := measured.Data.(metricdata.Gauge[int64])
		require.True(t, ok)
		require.Len(t, gauge.DataPoints, 1)
		assert.Equal(t, lag, gauge.DataPoints[0].Value)
		assert.Zero(t, gauge.DataPoints[0].Attributes.Len())
	}
	unavailable := errors.New("broker unavailable")
	source.EXPECT().Lag(gomock.Any()).Return(int64(0), unavailable)
	var data metricdata.ResourceMetrics
	require.ErrorIs(t, reader.Collect(t.Context(), &data), unavailable)
	require.Empty(t, data.ScopeMetrics)
}
