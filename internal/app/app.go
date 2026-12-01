package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/db"
)

var connectDatabase = db.Connect

type app struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

func Start(ctx context.Context, cfg *config.Config) error {
	setLogLevel(cfg.DebugMode)
	logger := slog.Default()

	logger.InfoContext(ctx, "starting application",
		slog.Bool("debug", cfg.DebugMode),
	)

	pool, err := connectDatabase(ctx, cfg.Database.ConnectionString())
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}

	logger.InfoContext(ctx, "database connected",
		slog.String("host", cfg.Database.Host),
		slog.Int("port", cfg.Database.Port),
		slog.String("database", cfg.Database.Name),
	)

	application := &app{db: pool, logger: logger}
	defer application.Close()

	return application.run(ctx)
}

func (a *app) run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (a *app) Close() {
	if a != nil && a.db != nil {
		a.db.Close()
		if a.logger != nil {
			a.logger.Info("database connection closed")
		}
	}
}

func setLogLevel(debug bool) {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: level,
	}))
	slog.SetDefault(logger)
}
