package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/cleanup"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/db"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
)

var connectDatabase = db.Connect
var migrateDatabase = db.Migrate

const (
	readHeaderTimeout = 5 * time.Second
	shutdownTimeout   = 10 * time.Second
)

type app struct {
	db          *pgxpool.Pool
	logger      *slog.Logger
	httpServer  *http.Server
	realtime    *realtime.Hub
	cleanupJobs []cleanup.Job
}

func Start(ctx context.Context, cfg *config.Config) error {
	if cfg.CleanupInterval <= 0 {
		return fmt.Errorf("cleanup interval must be positive: %s", cfg.CleanupInterval)
	}

	setLogLevel(cfg.DebugMode)
	logger := slog.Default()

	logger.InfoContext(ctx, "starting application",
		slog.Bool("debug", cfg.DebugMode),
	)

	if err := migrateDatabase(cfg.Database.ConnectionString(), "migrations"); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	logger.InfoContext(ctx, "database migrations applied")

	pool, err := connectDatabase(ctx, cfg.Database.ConnectionString())
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}

	logger.InfoContext(ctx, "database connected",
		slog.String("host", cfg.Database.Host),
		slog.Int("port", cfg.Database.Port),
		slog.String("database", cfg.Database.Name),
	)

	services := newServices(pool)
	application := &app{
		db:          pool,
		logger:      logger,
		realtime:    services.Realtime,
		cleanupJobs: services.Cleanup,
		httpServer: &http.Server{
			Addr:              net.JoinHostPort(cfg.HTTP.Host, strconv.Itoa(cfg.HTTP.Port)),
			Handler:           services.Routes,
			ReadHeaderTimeout: readHeaderTimeout,
		},
	}
	defer application.Close()

	return application.run(ctx, cfg.CleanupInterval)
}

func (a *app) run(ctx context.Context, cleanupInterval time.Duration) error {
	listener, err := net.Listen("tcp", a.httpServer.Addr)
	if err != nil {
		return fmt.Errorf("listen for HTTP requests on %s: %w", a.httpServer.Addr, err)
	}

	cleanupCtx, stopCleanup := context.WithCancel(ctx)
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		if err := cleanup.Run(cleanupCtx, a.db, a.logger, cleanupInterval, a.cleanupJobs); err != nil {
			a.logger.Error("run cleanup worker", "error", err)
		}
	}()
	defer func() {
		stopCleanup()
		<-cleanupDone
	}()

	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- a.httpServer.Serve(listener)
	}()
	a.logger.Info("HTTP server listening", slog.String("address", listener.Addr().String()))

	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		if err := a.httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown HTTP server: %w", err)
		}

		if err := <-serverErrors; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", err)
		}
		return nil
	}
}

func (a *app) Close() {
	if a != nil && a.realtime != nil {
		a.realtime.Shutdown()
	}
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
