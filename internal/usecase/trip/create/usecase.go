package create

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/model"
)

type UseCase struct {
	repository tripRepository
	txManager  txManager
	logger     *slog.Logger
	created    tripCounter
}

func NewUseCase(
	repository tripRepository,
	txManager txManager,
	logger *slog.Logger,
	created tripCounter,
) *UseCase {
	return &UseCase{
		repository: repository,
		txManager:  txManager,
		logger:     logger,
		created:    created,
	}
}

func (u *UseCase) Create(ctx context.Context, params domaintrip.CreateParams) (model.Trip, error) {
	return u.CreateWithRecord(ctx, params, nil)
}

func (u *UseCase) CreateWithRecord(ctx context.Context, params domaintrip.CreateParams, record func(context.Context, model.Trip) error) (model.Trip, error) {
	entity, err := domaintrip.NewTrip(params, time.Now())
	if err != nil {
		return model.Trip{}, err
	}

	trip := model.FromDomain(entity)

	var createdTrip model.Trip

	err = u.txManager.Do(ctx, func(txCtx context.Context) error {
		createdTrip, err = u.repository.Create(txCtx, trip)
		if err != nil {
			return err
		}

		err := u.repository.AddStatusHistory(txCtx, model.StatusHistory{
			TripID:   createdTrip.ID,
			ToStatus: domaintrip.StatusActive,
			Reason:   "trip created",
		})
		if err != nil {
			return err
		}

		if record != nil {
			return record(txCtx, createdTrip)
		}
		return nil
	})
	if err != nil {
		return model.Trip{}, fmt.Errorf("create trip: %w", err)
	}
	u.created.Add(ctx, 1)
	u.logger.InfoContext(
		ctx,
		"trip created",
		"trip_id", createdTrip.ID.String(),
	)

	return createdTrip, nil
}
