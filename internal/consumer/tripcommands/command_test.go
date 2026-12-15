package tripcommands

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validBody() map[string]any {
	return map[string]any{
		commandIDField: uuid.New().String(), userIDField: uuid.New().String(), driverIDField: uuid.New().String(),
		startPointField: map[string]any{latitudeField: 0, longitudeField: 0},
		endPointField:   map[string]any{latitudeField: 59.9, longitudeField: 30.3}, priceField: int64(0), issuedAtField: time.Now().UTC().Format(time.RFC3339),
	}
}

func messageWithBody(t *testing.T, body map[string]any) kafka.Message {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	return kafka.Message{Topic: "commands", Partition: 2, Offset: 42, Key: []byte{0, 255}, Value: payload, Headers: []kafka.Header{{Key: "content-type", Value: []byte("application/json")}, {Key: "trace", Value: []byte{0, 128}}}}
}
func validMessage(t *testing.T) kafka.Message { t.Helper(); return messageWithBody(t, validBody()) }

func TestDecode(t *testing.T) {
	body := validBody()
	body["future_field"] = map[string]any{"enabled": true}
	id, params, err := decode(messageWithBody(t, body).Value)
	require.NoError(t, err)
	assert.Equal(t, body[commandIDField], id.String())
	assert.Equal(t, body[userIDField], params.UserID.String())
	assert.Equal(t, body[driverIDField], params.DriverID.String())
	assert.Zero(t, params.Price)
	assert.Zero(t, params.StartLatitude)
	assert.Equal(t, 59.9, params.EndLatitude)
	for _, field := range []string{commandIDField, userIDField, driverIDField, startPointField, endPointField, priceField, issuedAtField} {
		t.Run("missing "+field, func(t *testing.T) {
			body := validBody()
			delete(body, field)
			_, _, err := decode(messageWithBody(t, body).Value)
			require.Error(t, err)
		})
		t.Run("null "+field, func(t *testing.T) {
			body := validBody()
			body[field] = nil
			_, _, err := decode(messageWithBody(t, body).Value)
			require.Error(t, err)
		})
	}
	tests := []struct {
		name, field string
		value       any
	}{
		{"bad uuid", commandIDField, "bad"},
		{"nil uuid", commandIDField, uuid.Nil.String()},
		{"bad time", issuedAtField, "not-time"},
		{"zero time", issuedAtField, "0001-01-01T00:00:00Z"},
		{"non UTC", issuedAtField, "2026-08-24T12:00:00+05:00"},
		{"negative price", priceField, -1},
		{"fraction price", priceField, 1.5},
		{"latitude range", startPointField, map[string]any{latitudeField: 91, longitudeField: 0}},
		{"longitude range", endPointField, map[string]any{latitudeField: 0, longitudeField: 181}},
		{"missing coordinate", startPointField, map[string]any{longitudeField: 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := validBody()
			body[tt.field] = tt.value
			_, _, err := decode(messageWithBody(t, body).Value)
			require.Error(t, err)
		})
	}
	for _, payload := range []string{"{", "null", "[]", "{} {}", "42", `"text"`} {
		_, _, err := decode([]byte(payload))
		require.Error(t, err)
	}
}
