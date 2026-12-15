package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

func TestGRPCConfig(t *testing.T) {
	setValidEnv(t)
	t.Setenv(pushTransportEnv, "")
	t.Setenv("PUSH_HTTP_URL", "")
	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, ":9091", cfg.GRPCAddr)
	assert.Equal(t, config.PushTransportGRPC, cfg.Push.Transport)
	assert.Equal(t, "localhost:9095", cfg.Push.GRPCAddr)
	assert.Nil(t, cfg.Push.HTTPURL)
}

func TestInvalidGRPCConfig(t *testing.T) {
	tests := []struct{ name, value string }{
		{grpcAddrEnv, ""},
		{grpcAddrEnv, "missing-port"},
		{grpcAddrEnv, ":0"},
		{grpcAddrEnv, ":65536"},
		{grpcAddrEnv, ":not-a-port"},
		{pushGRPCAddrEnv, ""},
		{pushGRPCAddrEnv, ":9095"},
		{pushGRPCAddrEnv, "localhost:-1"},
		{pushTransportEnv, "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name+tt.value, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv(pushTransportEnv, config.PushTransportGRPC)
			t.Setenv(tt.name, tt.value)
			_, err := config.Load()
			require.ErrorContains(t, err, tt.name)
		})
	}
}
