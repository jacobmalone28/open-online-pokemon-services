package cleanup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type execFunc func(context.Context, string, ...any) (pgconn.CommandTag, error)

func (f execFunc) Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error) {
	return f(ctx, query, args...)
}

var testJobs = []Job{
	{"challenge", "DELETE FROM challenge WHERE expires_at <= clock_timestamp()"},
	{"session", "DELETE FROM session WHERE expires_at <= clock_timestamp()"},
}

func TestRunRejectsNonPositiveInterval(t *testing.T) {
	for _, interval := range []time.Duration{0, -time.Second} {
		if err := Run(context.Background(), nil, nil, interval, testJobs); err == nil {
			t.Errorf("Run() with interval %s returned no error", interval)
		}
	}
}

func TestRunCleansImmediatelyAndContinuesAfterError(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var queries []string
	db := execFunc(func(_ context.Context, query string, _ ...any) (pgconn.CommandTag, error) {
		queries = append(queries, query)
		if len(queries) == 1 {
			return pgconn.CommandTag{}, errors.New("database failure")
		}
		cancel()
		return pgconn.NewCommandTag("DELETE 1"), nil
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx, db, logger, time.Hour, testJobs)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("cleanup did not run immediately")
	}

	if len(queries) != 2 || !strings.Contains(queries[0], "challenge") || !strings.Contains(queries[1], "session") {
		t.Fatalf("cleanup queries = %v, want challenge followed by session", queries)
	}
	if !strings.Contains(logs.String(), "database failure") {
		t.Errorf("cleanup error was not logged: %s", logs.String())
	}
}

func TestRunRetriesAndStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := make(chan string, 4)
	attempt := 0
	db := execFunc(func(_ context.Context, query string, _ ...any) (pgconn.CommandTag, error) {
		calls <- query
		attempt++
		if attempt == 1 {
			return pgconn.CommandTag{}, errors.New("temporary database failure")
		}
		return pgconn.NewCommandTag("DELETE 0"), nil
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx, db, slog.New(slog.NewTextHandler(io.Discard, nil)), 20*time.Millisecond, testJobs)
	}()

	for i := 0; i < 4; i++ {
		select {
		case <-calls:
		case <-time.After(2 * time.Second):
			t.Fatal("cleanup did not run twice")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not stop after cancellation")
	}
}

func TestRunCancelsActiveQuery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	db := execFunc(func(ctx context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
		close(started)
		<-ctx.Done()
		return pgconn.CommandTag{}, ctx.Err()
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx, db, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour, testJobs)
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("cleanup did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup did not cancel its active query")
	}
}
