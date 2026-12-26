package config_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/deadOk-core/GoTemplate/internal/config"
)

func TestWatchBufferConfig(t *testing.T) {
	for _, test := range []struct {
		value   string
		want    int
		invalid bool
	}{
		{"", 16, false}, {"1", 1, false}, {"64", 64, false}, {"0", 0, true}, {"-1", 0, true}, {"invalid", 0, true},
	} {
		t.Run(test.value, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv("WATCH_POSITIONS_BUFFER_SIZE", test.value)
			cfg, err := config.Load()
			if test.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.want, cfg.WatchBufferSize)
		})
	}
}
