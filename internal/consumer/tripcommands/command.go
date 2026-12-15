package tripcommands

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
)

var errInvalidPayload = errors.New("invalid command payload")

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}
type command struct {
	CommandID  uuid.UUID  `json:"command_id"`
	UserID     uuid.UUID  `json:"user_id"`
	DriverID   uuid.UUID  `json:"driver_id"`
	StartPoint *point     `json:"start_point"`
	EndPoint   *point     `json:"end_point"`
	Price      *int64     `json:"price"`
	IssuedAt   *time.Time `json:"issued_at"`
}

func decode(payload []byte) (uuid.UUID, domaintrip.CreateParams, error) {
	var input *command
	if err := json.Unmarshal(payload, &input); err != nil {
		return uuid.Nil, domaintrip.CreateParams{}, fmt.Errorf("%w: %w", errInvalidPayload, err)
	}
	if input == nil {
		return uuid.Nil, domaintrip.CreateParams{}, invalid("body", "must be an object")
	}
	if input.CommandID == uuid.Nil {
		return uuid.Nil, domaintrip.CreateParams{}, invalid("command_id", "must not be empty")
	}
	params, err := input.params()
	return input.CommandID, params, err
}

func (c *command) params() (domaintrip.CreateParams, error) {
	if c.StartPoint == nil || c.StartPoint.Latitude == nil || c.StartPoint.Longitude == nil {
		return domaintrip.CreateParams{}, invalid("start_point", "latitude and longitude are required")
	}
	if c.EndPoint == nil || c.EndPoint.Latitude == nil || c.EndPoint.Longitude == nil {
		return domaintrip.CreateParams{}, invalid("end_point", "latitude and longitude are required")
	}
	if c.Price == nil {
		return domaintrip.CreateParams{}, invalid("price", "is required")
	}
	if c.IssuedAt == nil || c.IssuedAt.IsZero() {
		return domaintrip.CreateParams{}, invalid("issued_at", "must not be empty")
	}
	if _, offset := c.IssuedAt.Zone(); offset != 0 {
		return domaintrip.CreateParams{}, invalid("issued_at", "must be UTC")
	}
	params := domaintrip.CreateParams{
		UserID: c.UserID, DriverID: c.DriverID, StartLatitude: *c.StartPoint.Latitude, StartLongitude: *c.StartPoint.Longitude,
		EndLatitude: *c.EndPoint.Latitude, EndLongitude: *c.EndPoint.Longitude, Price: *c.Price,
	}
	return params, params.Validate()
}

func invalid(field, message string) error {
	return &domaintrip.ValidationError{Field: field, Message: message}
}
