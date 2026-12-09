package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/cleanup"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/testdb"
)

func TestCleanupExpiredAuthenticationRecords(t *testing.T) {
	pool := testdb.New(t)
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
		if err := cleanup.Run(workerCtx, pool, slog.New(slog.NewTextHandler(io.Discard, nil)), 50*time.Millisecond, cleanupJobs); err != nil {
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
	pool := testdb.New(t)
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
	challengeHandler(pool).ServeHTTP(response, request)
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
