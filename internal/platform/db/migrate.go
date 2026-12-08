package db

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
)

// Migrate applies all pending migrations from migrationsPath.
func Migrate(connectionString, migrationsPath string) error {
	absolutePath, err := filepath.Abs(migrationsPath)
	if err != nil {
		return fmt.Errorf("resolve migrations path: %w", err)
	}

	sourceURL := (&url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(absolutePath),
	}).String()

	runner, err := migrate.New(sourceURL, connectionString)
	if err != nil {
		return fmt.Errorf("create migration runner: %w", err)
	}

	migrationErr := runner.Up()
	if errors.Is(migrationErr, migrate.ErrNoChange) {
		migrationErr = nil
	}

	sourceErr, databaseErr := runner.Close()
	return errors.Join(
		wrapMigrationError("apply migrations", migrationErr),
		wrapMigrationError("close migration source", sourceErr),
		wrapMigrationError("close migration database", databaseErr),
	)
}

func wrapMigrationError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", operation, err)
}
