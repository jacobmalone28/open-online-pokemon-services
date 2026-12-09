// Package identitytest creates accounts and sessions for other features' tests.
package identitytest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform"
)

type Account struct {
	ID    pgtype.UUID
	Token string
}

// CreateAccount inserts an account with a profile and a valid session.
// keyByte must be unique per account within a test database.
func CreateAccount(t *testing.T, pool *pgxpool.Pool, keyByte byte, username string) Account {
	t.Helper()
	key := strings.Repeat(fmt.Sprintf("%02x", keyByte), 32)
	var accountID pgtype.UUID
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO account (public_key) VALUES (decode($1, 'hex')) RETURNING id`,
		key,
	).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO profile (account_id, username, icon) VALUES ($1, $2, 'default')`,
		accountID, username,
	); err != nil {
		t.Fatal(err)
	}
	tokenBytes := make([]byte, 32)
	for i := range tokenBytes {
		tokenBytes[i] = keyByte
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	hash := sha256.Sum256([]byte(token))
	if _, err := pool.Exec(context.Background(), `INSERT INTO session
		(account_id, token_hash, expires_at) VALUES ($1, $2, $3)`,
		accountID, hash[:], time.Now().Add(time.Hour),
	); err != nil {
		t.Fatal(err)
	}
	return Account{ID: accountID, Token: token}
}

// Session is the result of the sign-in flow.
type Session struct {
	AccountID   string `json:"account_id"`
	AccessToken string `json:"access_token"`
	HasProfile  bool   `json:"has_profile"`
}

func NewSigningKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// SignIn runs the challenge and complete endpoints for key, creating the
// account on first use. The account has no profile unless one was created.
func SignIn(t *testing.T, pool *pgxpool.Pool, key ed25519.PrivateKey) Session {
	t.Helper()
	services := &platform.Services{DB: pool, Routes: http.NewServeMux()}
	auth.Register(services)

	body := fmt.Sprintf(`{"public_key":%q}`, base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
	response := httptest.NewRecorder()
	services.Routes.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/auth/challenge", strings.NewReader(body)))
	if response.Code != http.StatusOK {
		t.Fatalf("challenge status = %d; body = %s", response.Code, response.Body)
	}
	var challenge struct {
		ChallengeID string `json:"challenge_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}

	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(challenge.ChallengeID)))
	body = fmt.Sprintf(`{"challenge_id":%q,"signature":%q}`, challenge.ChallengeID, signature)
	response = httptest.NewRecorder()
	services.Routes.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/auth/complete", strings.NewReader(body)))
	if response.Code != http.StatusOK {
		t.Fatalf("authentication status = %d; body = %s", response.Code, response.Body)
	}
	var session Session
	if err := json.Unmarshal(response.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	return session
}
