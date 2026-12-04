package handler

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/cleanup"
)

func newTestDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL to run the PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)

	schema := fmt.Sprintf("challenge_test_%d", time.Now().UnixNano())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+quotedSchema+" CASCADE"); err != nil {
			t.Errorf("clean up test schema: %v", err)
		}
	})

	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	migrations, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range migrations {
		migration, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

func TestProfileSchema(t *testing.T) {
	pool := newTestDatabase(t)
	ctx := context.Background()

	var accountID string
	if err := pool.QueryRow(ctx,
		`INSERT INTO account (public_key) VALUES (decode(repeat('01', 32), 'hex')) RETURNING id`,
	).Scan(&accountID); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name     string
		username string
		icon     string
	}{
		{"empty username", "", "trainer"},
		{"whitespace username", " \t\n", "trainer"},
		{"username too long", strings.Repeat("é", 33), "trainer"},
		{"empty icon", "trainer", ""},
		{"whitespace icon", "trainer", " \t\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, `INSERT INTO profile (account_id, username, icon) VALUES ($1, $2, $3)`,
				accountID, tt.username, tt.icon)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Fatalf("insert error = %v, want check constraint violation", err)
			}
		})
	}

	_, err := pool.Exec(ctx, `INSERT INTO profile (account_id, username, icon) VALUES ($1, $2, $3)`,
		accountID, strings.Repeat("é", 32), "trainer")
	if err != nil {
		t.Fatalf("insert valid profile: %v", err)
	}

	_, err = pool.Exec(ctx, `INSERT INTO profile (account_id, username, icon) VALUES ($1, $2, $3)`,
		accountID, "trainer", "trainer")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("duplicate profile error = %v, want unique constraint violation", err)
	}
}

func TestCleanupExpiredAuthenticationRecords(t *testing.T) {
	pool := newTestDatabase(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `
		INSERT INTO challenge (public_key, expires_at) VALUES
			(decode(repeat('01', 32), 'hex'), clock_timestamp() - interval '1 minute'),
			(decode(repeat('02', 32), 'hex'), clock_timestamp() + interval '1 hour');
		WITH new_account AS (
			INSERT INTO account (public_key) VALUES (decode(repeat('03', 32), 'hex')) RETURNING id
		)
		INSERT INTO session (account_id, token_hash, expires_at, revoked_at)
		SELECT id, decode(repeat('04', 32), 'hex'), clock_timestamp() - interval '1 minute', NULL::timestamptz FROM new_account
		UNION ALL
		SELECT id, decode(repeat('05', 32), 'hex'), clock_timestamp() + interval '1 hour', NULL::timestamptz FROM new_account
		UNION ALL
		SELECT id, decode(repeat('06', 32), 'hex'), clock_timestamp() + interval '1 hour', clock_timestamp() FROM new_account
		UNION ALL
		SELECT id, decode(repeat('07', 32), 'hex'), clock_timestamp() - interval '1 minute', clock_timestamp() FROM new_account
	`)
	if err != nil {
		t.Fatal(err)
	}

	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := cleanup.Run(workerCtx, pool, slog.New(slog.NewTextHandler(io.Discard, nil)), 50*time.Millisecond); err != nil {
			t.Errorf("run cleanup: %v", err)
		}
	}()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		var challenges, sessions, expired, revoked int
		err := pool.QueryRow(ctx, `
			SELECT
				(SELECT count(*) FROM challenge),
				(SELECT count(*) FROM session),
				(SELECT count(*) FROM challenge WHERE expires_at <= clock_timestamp()) +
					(SELECT count(*) FROM session WHERE expires_at <= clock_timestamp()),
				(SELECT count(*) FROM session WHERE revoked_at IS NOT NULL)
		`).Scan(&challenges, &sessions, &expired, &revoked)
		if err != nil {
			t.Fatal(err)
		}
		if expired == 0 {
			if challenges != 1 || sessions != 2 || revoked != 1 {
				t.Fatalf("remaining challenges/sessions/revoked = %d/%d/%d, want 1/2/1", challenges, sessions, revoked)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cleanup did not remove %d expired records", expired)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO challenge (public_key, expires_at)
		VALUES (decode(repeat('08', 32), 'hex'), clock_timestamp() - interval '1 minute')
	`); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		var expired int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM challenge WHERE expires_at <= clock_timestamp()").Scan(&expired); err != nil {
			t.Fatal(err)
		}
		if expired == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cleanup did not run again at the configured interval")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChallengeStoresPublicKey(t *testing.T) {
	pool := newTestDatabase(t)
	ctx := context.Background()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]string{
		"public_key": base64.StdEncoding.EncodeToString(publicKey),
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/challenge", bytes.NewReader(body)).WithContext(ctx)
	response := httptest.NewRecorder()
	ChallengeHandler(pool).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body)
	}

	var challenge struct {
		ChallengeID string `json:"challenge_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	var storedKey []byte
	if err := pool.QueryRow(ctx, "SELECT public_key FROM challenge WHERE challenge_id = $1", challenge.ChallengeID).Scan(&storedKey); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedKey, publicKey) {
		t.Fatalf("stored public key = %x, want %x", storedKey, publicKey)
	}
}
