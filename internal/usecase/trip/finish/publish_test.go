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

func TestStorageFailureDoesNotPublish(t *testing.T) {
	for _, stage := range []string{"get", "finish", "history"} {
		t.Run(stage, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := NewMocktripRepository(ctrl)
			manager := NewMocktxManager(ctrl)
			publisher := NewMockeventPublisher(ctrl)
			counter := NewMocktripCounter(ctrl)
			useCase := finishusecase.NewUseCase(repository, manager, slog.New(slog.DiscardHandler), counter, publisher)
			failure := errors.New("storage failed")
			id := uuid.New()
			at := time.Now()
			active := model.Trip{ID: id, Status: domaintrip.StatusActive}
			completed := model.Trip{ID: id, Status: domaintrip.StatusCompleted, FinishedAt: &at}
			ctx := t.Context()
			manager.EXPECT().Do(ctx, gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) })
			if stage == "get" {
				repository.EXPECT().GetByID(ctx, id).Return(model.Trip{}, failure)
			} else {
				repository.EXPECT().GetByID(ctx, id).Return(active, nil)
				if stage == "finish" {
					repository.EXPECT().Finish(ctx, id).Return(model.Trip{}, failure)
				} else {
					repository.EXPECT().Finish(ctx, id).Return(completed, nil)
					repository.EXPECT().AddStatusHistory(ctx, gomock.Any()).Return(failure)
				}
			}
			result, err := useCase.Finish(ctx, id)
			require.ErrorIs(t, err, failure)
			assert.Empty(t, result)
		})
	}
}
