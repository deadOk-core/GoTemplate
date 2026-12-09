package create_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/mock/gomock"

	"github.com/deadOk-core/GoTemplate/internal/model"
	createusecase "github.com/deadOk-core/GoTemplate/internal/usecase/trip/create"
)

func TestCreateWithRecord(t *testing.T) {
	recordErr := errors.New("record failed")
	commitErr := errors.New("commit failed")
	tests := []struct {
		name                          string
		recordErr, commitErr, wantErr error
	}{
		{name: "commit all"},
		{name: "record error rolls back", recordErr: recordErr, wantErr: recordErr},
		{name: "commit error suppresses observations", commitErr: commitErr, wantErr: commitErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := NewMocktripRepository(ctrl)
			manager := NewMocktxManager(ctrl)
			counter := NewMocktripCounter(ctrl)
			useCase := createusecase.NewUseCase(repository, manager, slog.New(slog.DiscardHandler), counter)
			ctx := t.Context()
			txCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			trip := model.Trip{ID: uuid.New()}
			committed := false
			recorded := false
			manager.EXPECT().Do(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, fn func(context.Context) error) error {
				if err := fn(txCtx); err != nil {
					return err
				}
				committed = tt.commitErr == nil
				return tt.commitErr
			})
			gomock.InOrder(repository.EXPECT().Create(txCtx, gomock.Any()).Return(trip, nil), repository.EXPECT().AddStatusHistory(txCtx, gomock.Any()).Return(nil))
			if tt.wantErr == nil {
				counter.EXPECT().Add(ctx, int64(1)).Do(func(_ context.Context, _ int64, _ ...metric.AddOption) { assert.True(t, committed) })
			}
			result, err := useCase.CreateWithRecord(ctx, validCreateParams(), func(ctx context.Context, saved model.Trip) error {
				assert.Equal(t, txCtx, ctx)
				assert.Equal(t, trip, saved)
				assert.False(t, committed)
				recorded = true
				return tt.recordErr
			})
			assert.True(t, recorded)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, result)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, trip, result)
		})
	}
}
