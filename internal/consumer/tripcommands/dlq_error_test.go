package tripcommands

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/deadOk-core/GoTemplate/internal/infra/telemetry"
)

func TestDLQFailureIsLoggedOnce(t *testing.T) {
	var logs bytes.Buffer
	logger := telemetry.NewLogger(&logs, slog.LevelInfo, "trip-service")
	ctrl := gomock.NewController(t)
	dlq := NewMockwriter(ctrl)
	offline := errors.New("DLQ offline")
	dlq.EXPECT().WriteMessages(gomock.Any(), gomock.Any()).Return(offline)
	processor, err := NewProcessor(t.Context(), NewMockcommandCreator(ctrl), dlq, "trip.commands.v1.dlq", time.Second, logger, noop.NewMeterProvider().Meter("test"), tracenoop.NewTracerProvider().Tracer("test"))
	require.NoError(t, err)
	message := validMessage(t)
	message.Value = []byte("{")
	err = processor.Process(t.Context(), message)
	require.ErrorIs(t, err, offline)
	consumer := &Consumer{logger: logger}
	consumer.logPartitionFailure(t.Context(), message.Partition, err)
	lines := bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n"))
	require.Len(t, lines, 1)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(lines[0], &entry))
	assert.Equal(t, "ERROR", entry["level"])
	assert.Equal(t, "send command to DLQ failed", entry["msg"])
	assert.Equal(t, message.Topic, entry["topic"])
	assert.EqualValues(t, message.Partition, entry["partition"])
	assert.EqualValues(t, message.Offset, entry["offset"])
	assert.NotEmpty(t, entry["reason"])
	consumer.logPartitionFailure(t.Context(), message.Partition, errors.New("commit failed"))
	assert.Len(t, bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")), 2)
}
