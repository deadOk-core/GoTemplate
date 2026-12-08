package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

func TestBrokerOverrides(t *testing.T) {
	setValidEnv(t)
	t.Setenv(brokerBrokersEnv, "broker-a:9092, [::1]:9093")
	t.Setenv(brokerTimeoutEnv, "750ms")
	t.Setenv(consumerWorkersEnv, "2")
	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, []string{"broker-a:9092", "[::1]:9093"}, cfg.Broker.Brokers)
	assert.Equal(t, 750*time.Millisecond, cfg.Broker.RequestTimeout)
	assert.Equal(t, 2, cfg.Broker.ConsumerWorkers)
}

func TestInvalidBrokerConfig(t *testing.T) {
	tests := []struct{ name, value string }{
		{brokerBrokersEnv, ""},
		{brokerBrokersEnv, "missing-port"},
		{brokerBrokersEnv, ":9092"},
		{brokerBrokersEnv, "host:0"},
		{brokerBrokersEnv, "host:65536"},
		{brokerBrokersEnv, "host:bad"},
		{brokerBrokersEnv, "host:9092,"},
		{tripEventsTopicEnv, ""},
		{tripCommandsTopicEnv, ""},
		{tripCommandsDLQTopicEnv, ""},
		{consumerGroupEnv, ""},
		{consumerWorkersEnv, "0"},
		{consumerWorkersEnv, "-1"},
		{consumerWorkersEnv, "bad"},
		{brokerTimeoutEnv, "0s"},
		{brokerTimeoutEnv, "bad"},
	}
	for _, tt := range tests {
		t.Run(tt.name+tt.value, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv(tt.name, tt.value)
			_, err := config.Load()
			require.ErrorContains(t, err, tt.name)
		})
	}
}
