package createcommand

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

var errCommandAlreadyProcessed = errors.New("command already processed")

type UseCase struct {
	creator  tripCreator
	commands commandRepository
}

func NewUseCase(creator tripCreator, commands commandRepository) *UseCase {
	return &UseCase{creator: creator, commands: commands}
}

func (u *UseCase) Create(ctx context.Context, commandID uuid.UUID, params domaintrip.CreateParams) (model.CreateCommandResult, error) {
	if commandID == uuid.Nil {
		return model.CreateCommandResult{}, &domaintrip.ValidationError{Field: "command_id", Message: "must not be empty"}
	}
	tripID, found, err := u.commands.FindTripID(ctx, commandID)
	if err != nil {
		return model.CreateCommandResult{}, fmt.Errorf("lookup create command: %w", err)
	}
	if found {
		return model.CreateCommandResult{TripID: tripID, Duplicate: true}, nil
	}
	trip, err := u.creator.CreateWithRecord(ctx, params, func(txCtx context.Context, trip model.Trip) error {
		inserted, err := u.commands.Save(txCtx, commandID, trip.ID)
		if err != nil {
			return err
		}
		if !inserted {
			return errCommandAlreadyProcessed
		}
		return nil
	})
	if err == nil {
		return model.CreateCommandResult{TripID: trip.ID}, nil
	}
	if errors.Is(err, domaintrip.ErrDriverBusy) || errors.Is(err, errCommandAlreadyProcessed) {
		tripID, found, lookupErr := u.commands.FindTripID(ctx, commandID)
		if lookupErr != nil {
			return model.CreateCommandResult{}, fmt.Errorf("lookup concurrent command: %w", errors.Join(err, lookupErr))
		}
		if found {
			return model.CreateCommandResult{TripID: tripID, Duplicate: true}, nil
		}
	}
	return model.CreateCommandResult{}, fmt.Errorf("create trip from command: %w", err)
}
