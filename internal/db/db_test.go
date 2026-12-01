package db

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type stubTransactionStarter struct {
	tx       pgx.Tx
	beginErr error
}

func (s stubTransactionStarter) Begin(context.Context) (pgx.Tx, error) {
	return s.tx, s.beginErr
}

type stubTransaction struct {
	pgx.Tx
	commitErr   error
	rollbackErr error
	commits     int
	rollbacks   int
	rollbackCtx context.Context
}

func (s *stubTransaction) Commit(context.Context) error {
	s.commits++
	return s.commitErr
}

func (s *stubTransaction) Rollback(ctx context.Context) error {
	s.rollbacks++
	s.rollbackCtx = ctx
	return s.rollbackErr
}

func TestWithTransactionCommitsOnSuccess(t *testing.T) {
	tx := &stubTransaction{}

	err := WithTransaction(
		context.Background(),
		stubTransactionStarter{tx: tx},
		func(received pgx.Tx) error {
			if received != tx {
				t.Fatal("callback received a different transaction")
			}
			return nil
		},
	)

	if err != nil {
		t.Fatalf("WithTransaction() error = %v", err)
	}
	if tx.commits != 1 {
		t.Errorf("Commit() calls = %d, want 1", tx.commits)
	}
	if tx.rollbacks != 0 {
		t.Errorf("Rollback() calls = %d, want 0", tx.rollbacks)
	}
}

func TestWithTransactionRollsBackOnCallbackError(t *testing.T) {
	callbackErr := errors.New("callback failed")
	tx := &stubTransaction{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := WithTransaction(ctx, stubTransactionStarter{tx: tx}, func(pgx.Tx) error {
		return callbackErr
	})

	if !errors.Is(err, callbackErr) {
		t.Fatalf("WithTransaction() error = %v, want %v", err, callbackErr)
	}
	if tx.rollbacks != 1 {
		t.Errorf("Rollback() calls = %d, want 1", tx.rollbacks)
	}
	if tx.rollbackCtx.Err() != nil {
		t.Error("Rollback() context is canceled, want a non-canceled context")
	}
}

func TestWithTransactionReturnsBeginError(t *testing.T) {
	beginErr := errors.New("begin failed")

	err := WithTransaction(
		context.Background(),
		stubTransactionStarter{beginErr: beginErr},
		func(pgx.Tx) error { return nil },
	)

	if !errors.Is(err, beginErr) {
		t.Fatalf("WithTransaction() error = %v, want %v", err, beginErr)
	}
}

func TestWithTransactionRollsBackOnCommitError(t *testing.T) {
	commitErr := errors.New("commit failed")
	tx := &stubTransaction{commitErr: commitErr}

	err := WithTransaction(
		context.Background(),
		stubTransactionStarter{tx: tx},
		func(pgx.Tx) error { return nil },
	)

	if !errors.Is(err, commitErr) {
		t.Fatalf("WithTransaction() error = %v, want %v", err, commitErr)
	}
	if tx.rollbacks != 1 {
		t.Errorf("Rollback() calls = %d, want 1", tx.rollbacks)
	}
}

func TestWithTransactionRollsBackOnPanic(t *testing.T) {
	tx := &stubTransaction{}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("WithTransaction() did not propagate panic")
			}
		}()

		_ = WithTransaction(
			context.Background(),
			stubTransactionStarter{tx: tx},
			func(pgx.Tx) error { panic("callback failed") },
		)
	}()

	if tx.rollbacks != 1 {
		t.Errorf("Rollback() calls = %d, want 1", tx.rollbacks)
	}
}

func TestWithTransactionRejectsNilArguments(t *testing.T) {
	t.Run("database", func(t *testing.T) {
		err := WithTransaction(context.Background(), nil, func(pgx.Tx) error { return nil })
		if err == nil {
			t.Fatal("WithTransaction() error = nil, want an error")
		}
	})

	t.Run("function", func(t *testing.T) {
		err := WithTransaction(context.Background(), stubTransactionStarter{}, nil)
		if err == nil {
			t.Fatal("WithTransaction() error = nil, want an error")
		}
	})
}
