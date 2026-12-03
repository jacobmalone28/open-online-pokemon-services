package cleanup

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const queryTimeout = 30 * time.Second

var jobs = []struct {
	name  string
	query string
}{
	{"challenge", "DELETE FROM challenge WHERE expires_at <= clock_timestamp()"},
	{"session", "DELETE FROM session WHERE expires_at <= clock_timestamp()"},
}

type executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// Run removes expired records immediately and periodically until ctx is canceled.
func Run(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, interval time.Duration) error {
	return run(ctx, pool, logger, interval)
}

func run(ctx context.Context, db executor, logger *slog.Logger, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("cleanup interval must be positive: %s", interval)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		for _, job := range jobs {
			if ctx.Err() != nil {
				return nil
			}
			queryCtx, cancel := context.WithTimeout(ctx, queryTimeout)
			result, err := db.Exec(queryCtx, job.query)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					logger.ErrorContext(ctx, "delete expired records", "table", job.name, "error", err)
				}
				continue
			}
			if result.RowsAffected() > 0 {
				logger.InfoContext(ctx, "deleted expired records", "table", job.name, "count", result.RowsAffected())
			}
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
