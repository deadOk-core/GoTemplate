//go:build integration

package processedcommands_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"

	domaintrip "github.com/deadOk-core/GoTemplate/internal/domain/trip"
	"github.com/deadOk-core/GoTemplate/internal/infra/postgres/transaction"
	"github.com/deadOk-core/GoTemplate/internal/model"
	"github.com/deadOk-core/GoTemplate/internal/repository/processedcommands"
	triprepository "github.com/deadOk-core/GoTemplate/internal/repository/trip"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/create"
	"github.com/deadOk-core/GoTemplate/internal/usecase/trip/createcommand"
)

type fixture struct {
	pool     *pgxpool.Pool
	trips    *triprepository.Repository
	commands *processedcommands.Repository
	manager  *transaction.TransactionManager
	creator  *create.UseCase
	handler  *createcommand.UseCase
}

func newFixture(t *testing.T, drivers ...uuid.UUID) fixture {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	require.NotEmpty(t, databaseURL, "set TEST_DATABASE_URL")
	cfg, err := pgxpool.ParseConfig(databaseURL)
	require.NoError(t, err)
	cfg.MaxConns = 4
	cfg.MinConns = 0
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := pool.Exec(ctx, "DELETE FROM trips WHERE driver_id = ANY($1::uuid[])", drivers)
		assert.NoError(t, err)
	})
	commands := processedcommands.NewRepository(pool, 5*time.Second)
	trips := triprepository.NewRepository(pool, 5*time.Second)
	manager := transaction.NewTransactionManager(pool, 5*time.Second)
	creator := create.NewUseCase(trips, manager, slog.New(slog.DiscardHandler), noop.Int64Counter{})
	return fixture{pool: pool, trips: trips, commands: commands, manager: manager, creator: creator, handler: createcommand.NewUseCase(creator, commands)}
}

func params(driver uuid.UUID) domaintrip.CreateParams {
	return domaintrip.CreateParams{UserID: uuid.New(), DriverID: driver, StartLatitude: 55.75, StartLongitude: 37.61, EndLatitude: 55.80, EndLongitude: 37.70, Price: 1500}
}

func assertCounts(t *testing.T, f fixture, drivers []uuid.UUID, trips, histories, commands int) {
	t.Helper()
	var tripCount, historyCount, commandCount int
	err := f.pool.QueryRow(t.Context(), `
 SELECT
  (SELECT count(*) FROM trips WHERE driver_id = ANY($1::uuid[])),
  (SELECT count(*) FROM trip_status_history h JOIN trips t ON t.id = h.trip_id WHERE t.driver_id = ANY($1::uuid[])),
  (SELECT count(*) FROM processed_commands c JOIN trips t ON t.id = c.trip_id WHERE t.driver_id = ANY($1::uuid[]))
 `, drivers).Scan(&tripCount, &historyCount, &commandCount)
	require.NoError(t, err)
	assert.Equal(t, trips, tripCount)
	assert.Equal(t, histories, historyCount)
	assert.Equal(t, commands, commandCount)
}

func TestCreateCommandLifecycle(t *testing.T) {
	driver, commandID := uuid.New(), uuid.New()
	f := newFixture(t, driver)
	ctx := t.Context()
	input := params(driver)
	_, found, err := f.commands.FindTripID(ctx, commandID)
	require.NoError(t, err)
	require.False(t, found)

	result, err := f.handler.Create(ctx, commandID, input)
	require.NoError(t, err)
	require.False(t, result.Duplicate)
	require.NotEqual(t, uuid.Nil, result.TripID)
	assertCounts(t, f, []uuid.UUID{driver}, 1, 1, 1)
	var processedAt time.Time
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT processed_at FROM processed_commands WHERE command_id = $1", commandID).Scan(&processedAt))
	assert.False(t, processedAt.IsZero())

	duplicate, err := f.handler.Create(ctx, commandID, input)
	require.NoError(t, err)
	assert.Equal(t, model.CreateCommandResult{TripID: result.TripID, Duplicate: true}, duplicate)
	_, err = f.handler.Create(ctx, uuid.New(), input)
	require.ErrorIs(t, err, domaintrip.ErrDriverBusy)
	assertCounts(t, f, []uuid.UUID{driver}, 1, 1, 1)

	require.NoError(t, f.manager.Do(ctx, func(txCtx context.Context) error {
		_, err := f.trips.Finish(txCtx, result.TripID)
		if err != nil {
			return err
		}
		active := domaintrip.StatusActive
		return f.trips.AddStatusHistory(txCtx, model.StatusHistory{TripID: result.TripID, FromStatus: &active, ToStatus: domaintrip.StatusCompleted, Reason: "trip completed"})
	}))
	next, err := f.creator.Create(ctx, input)
	require.NoError(t, err)
	inserted, err := f.commands.Save(ctx, commandID, next.ID)
	require.NoError(t, err)
	assert.False(t, inserted)

	duplicate, err = f.handler.Create(ctx, commandID, input)
	require.NoError(t, err)
	assert.Equal(t, model.CreateCommandResult{TripID: result.TripID, Duplicate: true}, duplicate)
	assertCounts(t, f, []uuid.UUID{driver}, 2, 3, 1)
}

func TestConcurrentCreateCommand(t *testing.T) {
	for _, sameDriver := range []bool{true, false} {
		name := "different drivers"
		if sameDriver {
			name = "same driver"
		}
		t.Run(name, func(t *testing.T) {
			const deliveries = 8
			drivers := make([]uuid.UUID, deliveries)
			for i := range drivers {
				drivers[i] = uuid.New()
				if sameDriver && i > 0 {
					drivers[i] = drivers[0]
				}
			}
			f := newFixture(t, drivers...)
			commandID := uuid.New()
			start := make(chan struct{})
			type deliveryResult struct {
				result model.CreateCommandResult
				err    error
			}
			results := make(chan deliveryResult, deliveries)
			for _, driver := range drivers {
				go func() {
					<-start
					result, err := f.handler.Create(t.Context(), commandID, params(driver))
					results <- deliveryResult{result: result, err: err}
				}()
			}
			close(start)
			created := 0
			var tripID uuid.UUID
			for range deliveries {
				result := <-results
				require.NoError(t, result.err)
				if tripID == uuid.Nil {
					tripID = result.result.TripID
				}
				assert.Equal(t, tripID, result.result.TripID)
				if !result.result.Duplicate {
					created++
				}
			}
			assert.Equal(t, 1, created)
			assertCounts(t, f, drivers, 1, 1, 1)
		})
	}
}

type failingCommands struct {
	*processedcommands.Repository
	tripID uuid.UUID
	err    error
}

func (r *failingCommands) Save(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	inserted, err := r.Repository.Save(ctx, commandID, tripID)
	if err != nil {
		return false, err
	}
	r.tripID = tripID
	return inserted, r.err
}

func TestCreateCommandRollback(t *testing.T) {
	driver, commandID := uuid.New(), uuid.New()
	f := newFixture(t, driver)
	ctx := t.Context()
	injected := errors.New("failure after command insert")
	commands := &failingCommands{Repository: f.commands, err: injected}
	handler := createcommand.NewUseCase(f.creator, commands)
	_, err := handler.Create(ctx, commandID, params(driver))
	require.ErrorIs(t, err, injected)
	require.NotEqual(t, uuid.Nil, commands.tripID)
	_, err = f.trips.GetByID(ctx, commands.tripID)
	require.ErrorIs(t, err, domaintrip.ErrTripNotFound)
	_, found, err := f.commands.FindTripID(ctx, commandID)
	require.NoError(t, err)
	assert.False(t, found)
	assertCounts(t, f, []uuid.UUID{driver}, 0, 0, 0)
	var historyCount int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM trip_status_history WHERE trip_id = $1", commands.tripID).Scan(&historyCount))
	assert.Zero(t, historyCount)

	result, err := f.handler.Create(ctx, commandID, params(driver))
	require.NoError(t, err)
	assert.False(t, result.Duplicate)
	assertCounts(t, f, []uuid.UUID{driver}, 1, 1, 1)
}
