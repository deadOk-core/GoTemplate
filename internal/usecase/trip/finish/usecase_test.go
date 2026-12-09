package finish_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
	finishusecase "github.com/deadOk-core/GoTemplate/internal/usecase/trip/finish"
)

func TestUseCaseFinish(t *testing.T) {
	commitErr := errors.New("cannot commit transaction")
	publishErr := errors.New("broker unavailable")
	tests := []struct {
		name       string
		status     domaintrip.Status
		wantErr    error
		commitErr  error
		publishErr error
	}{
		{
			name:       "publish error keeps completed trip",
			status:     domaintrip.StatusActive,
			publishErr: publishErr,
		},
		{
			name:   "active trip",
			status: domaintrip.StatusActive,
		},
		{
			name:    "completed trip",
			status:  domaintrip.StatusCompleted,
			wantErr: domaintrip.ErrTripCompleted,
		},
		{
			name:      "commit error does not increment metric",
			status:    domaintrip.StatusActive,
			wantErr:   commitErr,
			commitErr: commitErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := NewMocktripRepository(ctrl)
			manager := NewMocktxManager(ctrl)
			counter := NewMocktripCounter(ctrl)
			publisher := NewMockeventPublisher(ctrl)
			useCase := finishusecase.NewUseCase(repository, manager, slog.New(slog.DiscardHandler), counter, publisher)

			ctx := t.Context()
			if tt.wantErr == nil {
				counter.EXPECT().Add(ctx, int64(1))
			}
			txCtx, cancel := context.WithCancel(ctx)
			defer cancel()

			input := model.Trip{
				ID:     uuid.New(),
				Status: tt.status,
			}

			// Для завершённой поездки задаём прежнее время завершения.
			if tt.status == domaintrip.StatusCompleted {
				at := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
				input.FinishedAt = &at
			}

			var savedTrip model.Trip
			committed := false

			manager.EXPECT().
				Do(ctx, gomock.Any()).
				DoAndReturn(func(
					_ context.Context,
					fn func(context.Context) error,
				) error {
					if err := fn(txCtx); err != nil {
						return err
					}
					committed = tt.commitErr == nil
					return tt.commitErr
				})

			getCall := repository.EXPECT().
				GetByID(txCtx, input.ID).
				Return(input, nil)

			if tt.status == domaintrip.StatusActive {
				fromStatus := domaintrip.StatusActive
				finishedAt := time.Date(2026, 10, 25, 13, 0, 0, 0, time.UTC)

				// Имитируем завершённую поездку, возвращённую репозиторием.
				savedTrip = input
				savedTrip.Status = domaintrip.StatusCompleted
				savedTrip.FinishedAt = &finishedAt
				savedTrip.UpdatedAt = finishedAt

				gomock.InOrder(
					getCall,
					repository.EXPECT().
						Finish(txCtx, input.ID).
						Return(savedTrip, nil),
					repository.EXPECT().
						AddStatusHistory(txCtx, model.StatusHistory{
							TripID:     input.ID,
							FromStatus: &fromStatus,
							ToStatus:   domaintrip.StatusCompleted,
							Reason:     "trip completed",
						}).
						Return(nil),
				)
			}

			if tt.wantErr == nil {
				publisher.EXPECT().PublishCompleted(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, trip model.Trip) error {
					assert.True(t, committed, "publication must follow commit")
					assert.Equal(t, savedTrip, trip)
					return tt.publishErr
				})
			}
			result, err := useCase.Finish(ctx, input.ID)

			if tt.wantErr != nil {
				// Для завершённой поездки сохранение и история
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, model.Trip{}, result)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, savedTrip, result)
		})
	}
}
