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

func NewDatabase(cfg config.DatabaseConfig) (*DB, error) {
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
