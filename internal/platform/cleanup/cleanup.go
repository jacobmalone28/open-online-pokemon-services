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

// Job deletes expired records from one table. Features contribute jobs when
// they register.
type Job struct {
	Name  string
	Query string
}

type executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// Run executes jobs immediately and periodically until ctx is canceled.
func Run(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, interval time.Duration, jobs []Job) error {
	return run(ctx, pool, logger, interval, jobs)
}

func run(ctx context.Context, db executor, logger *slog.Logger, interval time.Duration, jobs []Job) error {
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
			result, err := db.Exec(queryCtx, job.Query)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					logger.ErrorContext(ctx, "delete expired records", "table", job.Name, "error", err)
				}
				continue
			}
			if result.RowsAffected() > 0 {
				logger.InfoContext(ctx, "deleted expired records", "table", job.Name, "count", result.RowsAffected())
			}
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
