package createcommand_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/createcommand"
)

func TestCreateCommand(t *testing.T) {
	storageErr := errors.New("storage failed")
	lookupErr := errors.New("lookup failed")
	tests := []struct {
		name                string
		exists              bool
		firstErr            error
		createErr           error
		saveErr             error
		saveDuplicate       bool
		recheck             bool
		recheckErr          error
		callbackBeforeError bool
		wantDuplicate       bool
		wantErr             error
	}{
		{name: "new command"},
		{name: "known command", exists: true, wantDuplicate: true},
		{name: "lookup failure", firstErr: lookupErr, wantErr: lookupErr},
		{name: "create failure", createErr: storageErr, wantErr: storageErr},
		{name: "new command busy driver", createErr: domaintrip.ErrDriverBusy, wantErr: domaintrip.ErrDriverBusy},
		{name: "concurrent duplicate busy driver", createErr: domaintrip.ErrDriverBusy, recheck: true, wantDuplicate: true},
		{name: "concurrent duplicate command conflict", saveDuplicate: true, recheck: true, wantDuplicate: true},
		{name: "command save failure", saveErr: storageErr, wantErr: storageErr},
		{name: "commit failure", createErr: storageErr, callbackBeforeError: true, wantErr: storageErr},
		{name: "duplicate recheck failure", createErr: domaintrip.ErrDriverBusy, recheckErr: lookupErr, wantErr: lookupErr},
		{name: "conflict without stored command", saveDuplicate: true, wantErr: errors.New("command already processed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			commands := NewMockcommandRepository(ctrl)
			creator := NewMocktripCreator(ctrl)
			useCase := createcommand.NewUseCase(creator, commands)
			ctx := t.Context()
			txCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			id, createdID, storedID := uuid.New(), uuid.New(), uuid.New()
			params := domaintrip.CreateParams{UserID: uuid.New(), DriverID: uuid.New(), Price: 1450}
			first := commands.EXPECT().FindTripID(ctx, id).Return(storedID, tt.exists, tt.firstErr)
			if !tt.exists && tt.firstErr == nil {
				createCall := creator.EXPECT().CreateWithRecord(ctx, params, gomock.Any()).After(first).DoAndReturn(func(_ context.Context, _ domaintrip.CreateParams, record func(context.Context, model.Trip) error) (model.Trip, error) {
					if tt.createErr != nil && !tt.callbackBeforeError {
						return model.Trip{}, fmt.Errorf("create: %w", tt.createErr)
					}
					trip := model.Trip{ID: createdID}
					if err := record(txCtx, trip); err != nil {
						return model.Trip{}, fmt.Errorf("transaction: %w", err)
					}
					if tt.createErr != nil {
						return model.Trip{}, tt.createErr
					}
					return trip, nil
				})
				if tt.createErr == nil || tt.callbackBeforeError {
					commands.EXPECT().Save(txCtx, id, createdID).Return(!tt.saveDuplicate, tt.saveErr)
				}
				if errors.Is(tt.createErr, domaintrip.ErrDriverBusy) || tt.saveDuplicate {
					commands.EXPECT().FindTripID(ctx, id).After(createCall).Return(storedID, tt.recheck, tt.recheckErr)
				}
			}
			result, err := useCase.Create(ctx, id, params)
			if tt.wantErr != nil {
				require.Error(t, err)
				if tt.saveDuplicate && !tt.recheck {
					assert.ErrorContains(t, err, tt.wantErr.Error())
				} else {
					assert.ErrorIs(t, err, tt.wantErr)
				}
				assert.Empty(t, result)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantDuplicate, result.Duplicate)
			wantID := createdID
			if tt.wantDuplicate {
				wantID = storedID
			}
			assert.Equal(t, wantID, result.TripID)
		})
	}
}

func TestCreateCommandRequiresID(t *testing.T) {
	ctrl := gomock.NewController(t)
	useCase := createcommand.NewUseCase(NewMocktripCreator(ctrl), NewMockcommandRepository(ctrl))
	result, err := useCase.Create(t.Context(), uuid.Nil, domaintrip.CreateParams{})
	var validation *domaintrip.ValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, "command_id", validation.Field)
	assert.Empty(t, result)
}
