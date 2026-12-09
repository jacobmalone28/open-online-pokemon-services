package app

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/config"
)

func TestSetLogLevel(t *testing.T) {
	originalLogger := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(originalLogger)
	})

	t.Run("info by default", func(t *testing.T) {
		setLogLevel(false)

		if slog.Default().Enabled(context.Background(), slog.LevelDebug) {
			t.Error("debug logging is enabled, want disabled")
		}
	})

	t.Run("debug when configured", func(t *testing.T) {
		setLogLevel(true)

		if !slog.Default().Enabled(context.Background(), slog.LevelDebug) {
			t.Error("debug logging is disabled, want enabled")
		}
	})
}

func TestStartRunsAndClosesApplication(t *testing.T) {
	originalMigrator := migrateDatabase
	migrateDatabase = func(string, string) error {
		return nil
	}
	t.Cleanup(func() {
		migrateDatabase = originalMigrator
	})

	pool, err := pgxpool.New(context.Background(), "postgres://localhost/test")
	if err != nil {
		t.Fatalf("pgxpool.New() error = %v", err)
	}
	t.Cleanup(pool.Close)

	originalConnector := connectDatabase
	connectDatabase = func(context.Context, string) (*pgxpool.Pool, error) {
		return pool, nil
	}
	t.Cleanup(func() {
		connectDatabase = originalConnector
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = Start(ctx, &config.Config{CleanupInterval: time.Minute})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	_, err = pool.Acquire(context.Background())
	if err == nil {
		t.Error("Start() did not close the database connection")
	}
}

func TestStartReturnsDatabaseConnectionError(t *testing.T) {
	originalMigrator := migrateDatabase
	migrateDatabase = func(string, string) error {
		return nil
	}
	t.Cleanup(func() {
		migrateDatabase = originalMigrator
	})

	connectErr := errors.New("connection failed")

	originalConnector := connectDatabase
	connectDatabase = func(context.Context, string) (*pgxpool.Pool, error) {
		return nil, connectErr
	}
	t.Cleanup(func() {
		connectDatabase = originalConnector
	})

	err := Start(context.Background(), &config.Config{CleanupInterval: time.Minute})
	if !errors.Is(err, connectErr) {
		t.Fatalf("Start() error = %v, want %v", err, connectErr)
	}
}

func TestStartReturnsMigrationError(t *testing.T) {
	migrationErr := errors.New("migration failed")

	originalMigrator := migrateDatabase
	migrateDatabase = func(string, string) error {
		return migrationErr
	}

	t.Cleanup(func() {
		migrateDatabase = originalMigrator
	})

	originalConnector := connectDatabase
	connectCalled := false
	connectDatabase = func(context.Context, string) (*pgxpool.Pool, error) {
		connectCalled = true
		return nil, nil
	}
	t.Cleanup(func() {
		connectDatabase = originalConnector
	})

	err := Start(context.Background(), &config.Config{CleanupInterval: time.Minute})
	if !errors.Is(err, migrationErr) {
		t.Fatalf("Start() error = %v, want %v", err, migrationErr)
	}
	if connectCalled {
		t.Error("database connection attempted after migration failure")
	}
}

func TestStartRejectsInvalidCleanupInterval(t *testing.T) {
	if err := Start(context.Background(), &config.Config{}); err == nil {
		t.Fatal("Start() accepted a zero cleanup interval")
	}
}
