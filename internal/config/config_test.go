package config_test

import (
	"log/slog"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

const (
	watchBufferEnv            = "WATCH_POSITIONS_BUFFER_SIZE"
	brokerBrokersEnv          = "BROKER_BROKERS"
	tripEventsTopicEnv        = "TRIP_EVENTS_TOPIC"
	tripCommandsTopicEnv      = "TRIP_COMMANDS_TOPIC"
	tripCommandsDLQTopicEnv   = "TRIP_COMMANDS_DLQ_TOPIC"
	consumerGroupEnv          = "CONSUMER_GROUP"
	consumerWorkersEnv        = "CONSUMER_WORKERS"
	brokerTimeoutEnv          = "BROKER_REQUEST_TIMEOUT"
	grpcAddrEnv               = "GRPC_ADDR"
	pushGRPCAddrEnv           = "PUSH_GRPC_ADDR"
	pushTransportEnv          = "PUSH_TRANSPORT"
	databaseMaxConnsEnv       = "DATABASE_MAX_CONNS"
	databaseMinConnsEnv       = "DATABASE_MIN_CONNS"
	serviceNameEnv            = "OTEL_SERVICE_NAME"
	otelEndpointEnv           = "OTEL_EXPORTER_OTLP_ENDPOINT"
	otelProtocolEnv           = "OTEL_EXPORTER_OTLP_PROTOCOL"
	otelResourceAttributesEnv = "OTEL_RESOURCE_ATTRIBUTES"
	otelSamplerEnv            = "OTEL_TRACES_SAMPLER"
	pushHTTPURLEnv            = "PUSH_HTTP_URL"
	pushTimeoutEnv            = "PUSH_REQUEST_TIMEOUT"
	positionCheckIntervalEnv  = "POSITION_CHECK_INTERVAL"
	positionStaleAfterEnv     = "POSITION_STALE_AFTER"
	positionWorkersEnv        = "POSITION_WORKERS"
	positionQueueSizeEnv      = "POSITION_QUEUE_SIZE"
)

func setValidEnv(t *testing.T) {
	t.Helper()

	values := map[string]string{
		"HTTP_ADDR":                  ":8080",
		brokerBrokersEnv:             "localhost:19092",
		tripEventsTopicEnv:           "trip.events.v1",
		tripCommandsTopicEnv:         "trip.commands.v1",
		tripCommandsDLQTopicEnv:      "trip.commands.v1.dlq",
		consumerGroupEnv:             testServiceName,
		consumerWorkersEnv:           "",
		brokerTimeoutEnv:             "",
		grpcAddrEnv:                  ":9091",
		watchBufferEnv:               "",
		pushTransportEnv:             config.PushTransportHTTP,
		pushGRPCAddrEnv:              "localhost:9095",
		"LOG_LEVEL":                  "info",
		"SHUTDOWN_TIMEOUT":           "10s",
		"DATABASE_URL":               "postgres://test@localhost/test",
		databaseMaxConnsEnv:          "10",
		databaseMinConnsEnv:          "2",
		"DATABASE_MAX_CONN_LIFETIME": "30m",
		"DATABASE_CONNECT_TIMEOUT":   "5s",
		"DATABASE_QUERY_TIMEOUT":     "3s",
		serviceNameEnv:               testServiceName,
		otelEndpointEnv:              "http://localhost:4318",
		otelProtocolEnv:              "http/protobuf",
		otelResourceAttributesEnv:    "service.namespace=tripgo,deployment.environment=local",
		otelSamplerEnv:               "parentbased_always_on",
		pushHTTPURLEnv:               "http://localhost:8090",
		pushTimeoutEnv:               "",
		positionCheckIntervalEnv:     "",
		positionStaleAfterEnv:        "",
		positionWorkersEnv:           "",
		positionQueueSizeEnv:         "",
	}

	for name, value := range values {
		t.Setenv(name, value)
	}
}

func TestLoad(t *testing.T) {
	setValidEnv(t)

	got, err := config.Load()
	if err != nil {
		t.Fatalf("Load returned an error: %v", err)
	}

	want := config.Config{
		HTTPAddr:        ":8080",
		GRPCAddr:        ":9091",
		WatchBufferSize: 16,
		LogLevel:        slog.LevelInfo,
		ShutdownTimeout: 10 * time.Second,
		Database: config.DatabaseConfig{
			URL:             "postgres://test@localhost/test",
			MaxConns:        10,
			MinConns:        2,
			MaxConnLifetime: 30 * time.Minute,
			ConnectTimeout:  5 * time.Second,
			QueryTimeout:    3 * time.Second,
		},
		Positions: config.PositionsConfig{
			CheckInterval: 30 * time.Second,
			StaleAfter:    time.Minute,
			Workers:       4,
			QueueSize:     100,
		},
		Push: config.PushConfig{
			Transport:      config.PushTransportHTTP,
			HTTPURL:        &url.URL{Scheme: "http", Host: "localhost:8090"},
			RequestTimeout: time.Second,
		},
		Broker:       config.BrokerConfig{Brokers: []string{"localhost:19092"}, EventsTopic: "trip.events.v1", CommandsTopic: "trip.commands.v1", CommandsDLQTopic: "trip.commands.v1.dlq", ConsumerGroup: testServiceName, ConsumerWorkers: 3, RequestTimeout: 5 * time.Second},
		ServiceName:  testServiceName,
		OTLPEndpoint: "http://localhost:4318",
		OTLPProtocol: "http/protobuf",
	}

	assert.Equal(t, want, got)
}

func TestLoadInvalid(t *testing.T) {
	tests := []struct {
		name  string
		env   string
		value string
	}{
		{
			name:  "empty HTTP address",
			env:   "HTTP_ADDR",
			value: "",
		},
		{
			name:  "empty database URL",
			env:   "DATABASE_URL",
			value: "",
		},
		{
			name:  "invalid log level",
			env:   "LOG_LEVEL",
			value: "banana",
		},
		{
			name:  "invalid duration",
			env:   "SHUTDOWN_TIMEOUT",
			value: "ten seconds",
		},
		{
			name:  "zero timeout",
			env:   "DATABASE_QUERY_TIMEOUT",
			value: "0s",
		},
		{
			name:  "negative timeout",
			env:   "DATABASE_CONNECT_TIMEOUT",
			value: "-1s",
		},
		{
			name:  "invalid connection count",
			env:   databaseMaxConnsEnv,
			value: "ten",
		},
		{
			name:  "connection count overflow",
			env:   databaseMaxConnsEnv,
			value: "2147483648",
		},
		{
			name:  "zero maximum connections",
			env:   databaseMaxConnsEnv,
			value: "0",
		},
		{
			name:  "negative minimum connections",
			env:   databaseMinConnsEnv,
			value: "-1",
		},
		{
			name:  "minimum exceeds maximum",
			env:   databaseMinConnsEnv,
			value: "11",
		},
		{
			name:  "empty service name",
			env:   serviceNameEnv,
			value: "",
		},
		{
			name:  "empty OTLP endpoint",
			env:   otelEndpointEnv,
			value: "",
		},
		{
			name:  "invalid OTLP endpoint",
			env:   otelEndpointEnv,
			value: "localhost:4318",
		},
		{
			name:  "empty OTLP protocol",
			env:   otelProtocolEnv,
			value: "",
		},
		{
			name:  "unsupported OTLP protocol",
			env:   otelProtocolEnv,
			value: "grpc",
		},
		{
			name:  "empty resource attributes",
			env:   otelResourceAttributesEnv,
			value: "",
		},
		{
			name:  "empty trace sampler",
			env:   otelSamplerEnv,
			value: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv(tt.env, tt.value)

			got, err := config.Load()

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.env)
			assert.Equal(t, config.Config{}, got)
		})
	}
}

func TestLoadZeroMinConns(t *testing.T) {
	setValidEnv(t)
	t.Setenv(databaseMinConnsEnv, "0")

	got, err := config.Load()

	require.NoError(t, err)
	assert.Equal(t, int32(0), got.Database.MinConns)
}

const (
	testServiceName = "trip-service"
)
