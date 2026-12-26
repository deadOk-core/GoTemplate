package processedcommands

import (
	"context"
	"errors"
	"fmt"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/deadOk-core/GoTemplate/internal/infra/postgres/transaction"
)

type Repository struct {
	pool         *pgxpool.Pool
	queryTimeout time.Duration
}

func NewRepository(pool *pgxpool.Pool, queryTimeout time.Duration) *Repository {
	return &Repository{pool: pool, queryTimeout: queryTimeout}
}

func (r *Repository) FindTripID(ctx context.Context, commandID uuid.UUID) (uuid.UUID, bool, error) {
	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	query, args, err := sq.Select("trip_id").From("processed_commands").Where(sq.Eq{"command_id": commandID}).PlaceholderFormat(sq.Dollar).ToSql()
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("build find processed command query: %w", err)
	}
	var id uuid.UUID
	err = transaction.Executor(queryCtx, r.pool).QueryRow(queryCtx, query, args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("find processed command: %w", err)
	}
	return id, true, nil
}

func (r *Repository) Save(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	query, args, err := sq.Insert("processed_commands").Columns("command_id", "trip_id").Values(commandID, tripID).
		Suffix("ON CONFLICT (command_id) DO NOTHING").PlaceholderFormat(sq.Dollar).ToSql()
	if err != nil {
		return false, fmt.Errorf("build save processed command query: %w", err)
	}
	tag, err := transaction.Executor(queryCtx, r.pool).Exec(queryCtx, query, args...)
	if err != nil {
		return false, fmt.Errorf("save processed command: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
