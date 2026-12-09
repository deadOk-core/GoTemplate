//go:build integration

package transaction_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/deadOk-core/GoTemplate/internal/infra/postgres/transaction"
)

func singleConnectionPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	address := os.Getenv("TEST_DATABASE_URL")
	require.NotEmpty(t, address)
	cfg, err := pgxpool.ParseConfig(address)
	require.NoError(t, err)
	cfg.MaxConns = 1
	cfg.MinConns = 0
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func TestBeginIsBoundedWhilePoolIsExhausted(t *testing.T) {
	pool := singleConnectionPool(t)
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	held, err := pool.Acquire(parent)
	require.NoError(t, err)
	defer held.Release()
	manager := transaction.NewTransactionManager(pool, 100*time.Millisecond)
	err = manager.Do(parent, func(context.Context) error { t.Fatal("callback must not start"); return nil })
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NoError(t, parent.Err())
}

func TestBeginDeadlineDoesNotCancelCallbackAndNestedTransaction(t *testing.T) {
	pool := singleConnectionPool(t)
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	manager := transaction.NewTransactionManager(pool, 100*time.Millisecond)
	require.NoError(t, manager.Do(parent, func(ctx context.Context) error {
		parentDeadline, _ := parent.Deadline()
		callbackDeadline, _ := ctx.Deadline()
		assert.Equal(t, parentDeadline, callbackDeadline)
		var outer int64
		err := transaction.Executor(ctx, pool).QueryRow(ctx, "SELECT txid_current()").Scan(&outer)
		if err != nil {
			return err
		}
		return manager.Do(ctx, func(nested context.Context) error {
			var inner int64
			err := transaction.Executor(nested, pool).QueryRow(nested, "SELECT txid_current()").Scan(&inner)
			assert.Equal(t, outer, inner)
			return err
		})
	}))
}

func TestRollbackAfterCancellationKeepsConnectionReusable(t *testing.T) {
	pool := singleConnectionPool(t)
	manager := transaction.NewTransactionManager(pool, time.Second)
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	failed := errors.New("callback failed")
	var beforePID uint32
	err := manager.Do(parent, func(ctx context.Context) error {
		if err := transaction.Executor(ctx, pool).QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&beforePID); err != nil {
			return err
		}
		cancel()
		return failed
	})
	require.ErrorIs(t, err, failed)
	cleanup, cancelCleanup := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelCleanup()
	conn, err := pool.Acquire(cleanup)
	require.NoError(t, err)
	defer conn.Release()
	assert.Equal(t, beforePID, conn.Conn().PgConn().PID())
	var one int
	require.NoError(t, conn.QueryRow(cleanup, "SELECT 1").Scan(&one))
	assert.Equal(t, 1, one)
}
