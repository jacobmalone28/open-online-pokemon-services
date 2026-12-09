package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect opens a PostgreSQL connection pool and verifies that the server is
// reachable before returning it.
func Connect(ctx context.Context, connectionString string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, connectionString)
	if err != nil {
		return nil, fmt.Errorf("create postgres connection pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	return pool, nil
}

// TransactionStarter is implemented by pgxpool.Pool.
type TransactionStarter interface {
	Begin(context.Context) (pgx.Tx, error)
}

// WithTransaction runs fn in a transaction, rolling back when fn fails and
// committing when it succeeds.
func WithTransaction(ctx context.Context, db TransactionStarter, fn func(pgx.Tx) error) error {
	if db == nil {
		return errors.New("begin transaction: database is nil")
	}
	if fn == nil {
		return errors.New("run transaction: function is nil")
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	if tx == nil {
		return errors.New("begin transaction: transaction is nil")
	}

	finished := false
	defer func() {
		if !finished {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	if err := fn(tx); err != nil {
		rollbackErr := tx.Rollback(context.WithoutCancel(ctx))
		finished = true
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			return fmt.Errorf("transaction callback: %w", errors.Join(err, rollbackErr))
		}
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		rollbackErr := tx.Rollback(context.WithoutCancel(ctx))
		finished = true
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			return fmt.Errorf("commit transaction: %w", errors.Join(err, rollbackErr))
		}
		return fmt.Errorf("commit transaction: %w", err)
	}

	finished = true
	return nil
}
