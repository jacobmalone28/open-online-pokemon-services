package database

import (
	"fmt"
	"time"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/schema"
)

func Init(cfg config.DatabaseConfig) (*DB, error) {
	return ConnectAndMigrateWithRetry(cfg, 12, 2*time.Second)
}

func ConnectAndMigrateWithRetry(cfg config.DatabaseConfig, maxAttempts int, delay time.Duration) (*DB, error) {
	var lastErr error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		db, err := NewDatabase(cfg)
		if err != nil {
			lastErr = err
		} else {
			if err := schema.RunMigrations(cfg); err != nil {
				lastErr = fmt.Errorf("run migrations: %w", err)
				db.Close()
			} else {
				return db, nil
			}
		}

		if attempt < maxAttempts {
			time.Sleep(delay)
		}
	}

	return nil, fmt.Errorf("database initialization failed after %d attempts: %w", maxAttempts, lastErr)
}
