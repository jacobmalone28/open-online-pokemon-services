package database

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
)

type DB struct {
	Conn *pgx.Conn
}

func Connect(cfg config.DatabaseConfig) (*DB, error) {
	url := fmt.Sprintf("postgres://%s:%s@%s:%d/%s",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.DBName)
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	return &DB{Conn: conn}, nil
}

func (db *DB) Close() {
	db.Conn.Close(context.Background())
}

func (db *DB) Transaction(ctx context.Context, fn func() error) error {
	tx, err := db.Conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := fn(); err != nil {
		return fmt.Errorf("transaction function: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}
