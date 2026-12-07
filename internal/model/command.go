package model

import "github.com/google/uuid"

type CreateCommandResult struct {
	TripID    uuid.UUID
	Duplicate bool
}
