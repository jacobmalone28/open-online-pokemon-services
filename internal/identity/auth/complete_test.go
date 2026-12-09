package auth

import (
	"bytes"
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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/testdb"
)

func TestCompleteValidatesRequest(t *testing.T) {
	challengeID := "550e8400-e29b-41d4-a716-446655440000"
	signature := base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	valid := fmt.Sprintf(`{"challenge_id":%q,"signature":%q}`, challengeID, signature)
	for _, test := range []struct {
		name string
		body string
		code int
	}{
		{"empty", "", http.StatusBadRequest},
		{"malformed JSON", "{", http.StatusBadRequest},
		{"null", "null", http.StatusBadRequest},
		{"array", "[]", http.StatusBadRequest},
		{"trailing JSON", valid + " null", http.StatusBadRequest},
		{"unknown field", `{"challenge_id":"` + challengeID + `","signature":"` + signature + `","extra":true}`, http.StatusBadRequest},
		{"missing challenge ID", `{"signature":"` + signature + `"}`, http.StatusBadRequest},
		{"invalid challenge ID", `{"challenge_id":"invalid","signature":"` + signature + `"}`, http.StatusBadRequest},
		{"missing signature", `{"challenge_id":"` + challengeID + `"}`, http.StatusBadRequest},
		{"invalid base64", `{"challenge_id":"` + challengeID + `","signature":"!"}`, http.StatusBadRequest},
		{"short signature", `{"challenge_id":"` + challengeID + `","signature":"YQ=="}`, http.StatusBadRequest},
		{"oversized body", valid + strings.Repeat(" ", 1024), http.StatusBadRequest},
		{"database unavailable", valid, http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/complete", strings.NewReader(test.body))
			response := httptest.NewRecorder()
			completeHandler(nil).ServeHTTP(response, request)
			if response.Code != test.code {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, test.code, response.Body)
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Error("response must not be cached")
			}
		})
	}
}

func createSignedChallenge(t *testing.T, pool *pgxpool.Pool, privateKey ed25519.PrivateKey) (string, string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{
		"public_key": base64.StdEncoding.EncodeToString(privateKey.Public().(ed25519.PublicKey)),
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/challenge", bytes.NewReader(body))
	response := httptest.NewRecorder()
	challengeHandler(pool).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("challenge status = %d; body = %s", response.Code, response.Body)
	}
	var challenge struct {
		ChallengeID string `json:"challenge_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	signature := ed25519.Sign(privateKey, []byte(challenge.ChallengeID))
	return challenge.ChallengeID, base64.StdEncoding.EncodeToString(signature)
}

func sendCompletion(pool *pgxpool.Pool, challengeID, signature string) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"challenge_id":%q,"signature":%q}`, challengeID, signature)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/complete", strings.NewReader(body))
	response := httptest.NewRecorder()
	completeHandler(pool).ServeHTTP(response, request)
	return response
}

func newSigningKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestCompleteRegistersAndAuthenticatesAccount(t *testing.T) {
	pool := testdb.New(t)
	key := newSigningKey(t)
	var accountID, previousToken string
	for attempt := 0; attempt < 2; attempt++ {
		challengeID, signature := createSignedChallenge(t, pool, key)
		start := time.Now().Unix()
		response := sendCompletion(pool, challengeID, signature)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d; body = %s", response.Code, response.Body)
		}
		var result completeResponse
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.IsNewAccount != (attempt == 0) {
			t.Errorf("is_new_account = %v on attempt %d", result.IsNewAccount, attempt)
		}
		if attempt == 0 {
			accountID = result.AccountID
		} else if result.AccountID != accountID {
			t.Errorf("account ID = %q, want %q", result.AccountID, accountID)
		}
		tokenBytes, err := base64.RawURLEncoding.DecodeString(result.AccessToken)
		if err != nil || len(tokenBytes) != 32 || result.AccessToken == previousToken {
			t.Fatal("expected a fresh base64url token containing 32 bytes")
		}
		previousToken = result.AccessToken
		if result.ExpiresAt < start+3600 || result.ExpiresAt > time.Now().Unix()+3600 {
			t.Errorf("unexpected session expiry: %d", result.ExpiresAt)
		}
		hash := sha256.Sum256([]byte(result.AccessToken))
		var expiresAt time.Time
		err = pool.QueryRow(context.Background(),
			"SELECT expires_at FROM session WHERE account_id = $1 AND token_hash = $2",
			accountID, hash[:],
		).Scan(&expiresAt)
		if err != nil {
			t.Fatal(err)
		}
		if expiresAt.Unix() != result.ExpiresAt {
			t.Errorf("stored expiry = %v, response = %d", expiresAt, result.ExpiresAt)
		}
		if replay := sendCompletion(pool, challengeID, signature); replay.Code != http.StatusUnauthorized {
			t.Fatalf("replayed challenge status = %d, want 401", replay.Code)
		}
	}
	var accounts, sessions, challenges int
	if err := pool.QueryRow(context.Background(),
		"SELECT (SELECT count(*) FROM account), (SELECT count(*) FROM session), (SELECT count(*) FROM challenge)",
	).Scan(&accounts, &sessions, &challenges); err != nil {
		t.Fatal(err)
	}
	if accounts != 1 || sessions != 2 || challenges != 0 {
		t.Errorf("accounts/sessions/challenges = %d/%d/%d, want 1/2/0", accounts, sessions, challenges)
	}
}

func TestCompleteRejectsInvalidChallenges(t *testing.T) {
	for _, kind := range []string{"unknown", "expired", "wrong signature"} {
		t.Run(kind, func(t *testing.T) {
			pool := testdb.New(t)
			challengeID, signature := createSignedChallenge(t, pool, newSigningKey(t))
			switch kind {
			case "unknown":
				challengeID = "550e8400-e29b-41d4-a716-446655440000"
			case "expired":
				if _, err := pool.Exec(context.Background(),
					"UPDATE challenge SET expires_at = clock_timestamp() - interval '1 second' WHERE challenge_id = $1", challengeID,
				); err != nil {
					t.Fatal(err)
				}
			case "wrong signature":
				signature = base64.StdEncoding.EncodeToString(ed25519.Sign(newSigningKey(t), []byte(challengeID)))
			}
			response := sendCompletion(pool, challengeID, signature)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body = %s", response.Code, response.Body)
			}
			var challenges, accounts, sessions int
			if err := pool.QueryRow(context.Background(),
				"SELECT (SELECT count(*) FROM challenge), (SELECT count(*) FROM account), (SELECT count(*) FROM session)",
			).Scan(&challenges, &accounts, &sessions); err != nil {
				t.Fatal(err)
			}
			if challenges != 1 || accounts != 0 || sessions != 0 {
				t.Errorf("challenges/accounts/sessions = %d/%d/%d, want 1/0/0", challenges, accounts, sessions)
			}
		})
	}
}

func TestCompleteRollsBackOnSessionFailure(t *testing.T) {
	pool := testdb.New(t)
	challengeID, signature := createSignedChallenge(t, pool, newSigningKey(t))
	if _, err := pool.Exec(context.Background(),
		"ALTER TABLE session ADD CONSTRAINT reject_test_session CHECK (false)",
	); err != nil {
		t.Fatal(err)
	}
	response := sendCompletion(pool, challengeID, signature)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body = %s", response.Code, response.Body)
	}
	var challenges, accounts int
	if err := pool.QueryRow(context.Background(),
		"SELECT (SELECT count(*) FROM challenge), (SELECT count(*) FROM account)",
	).Scan(&challenges, &accounts); err != nil {
		t.Fatal(err)
	}
	if challenges != 1 || accounts != 0 {
		t.Errorf("challenges/accounts = %d/%d, want 1/0", challenges, accounts)
	}
	if _, err := pool.Exec(context.Background(), "ALTER TABLE session DROP CONSTRAINT reject_test_session"); err != nil {
		t.Fatal(err)
	}
	if retry := sendCompletion(pool, challengeID, signature); retry.Code != http.StatusOK {
		t.Fatalf("retry status = %d, want 200; body = %s", retry.Code, retry.Body)
	}
}

func TestCompleteConcurrentRequests(t *testing.T) {
	for _, sameChallenge := range []bool{true, false} {
		t.Run(fmt.Sprintf("same_challenge=%v", sameChallenge), func(t *testing.T) {
			pool := testdb.New(t)
			key := newSigningKey(t)
			challengeID, signature := createSignedChallenge(t, pool, key)
			otherChallengeID, otherSignature := challengeID, signature
			if !sameChallenge {
				otherChallengeID, otherSignature = createSignedChallenge(t, pool, key)
			}
			var responses [2]*httptest.ResponseRecorder
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i, input := range [][2]string{{challengeID, signature}, {otherChallengeID, otherSignature}} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					responses[i] = sendCompletion(pool, input[0], input[1])
				}()
			}
			close(start)
			wg.Wait()
			successes, newAccounts := 0, 0
			var accountID string
			for _, response := range responses {
				if response.Code == http.StatusOK {
					successes++
					var result completeResponse
					if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
						t.Fatal(err)
					}
					if result.IsNewAccount {
						newAccounts++
					}
					if accountID != "" && accountID != result.AccountID {
						t.Fatal("concurrent registration created different accounts")
					}
					accountID = result.AccountID
				} else if response.Code != http.StatusUnauthorized || !sameChallenge {
					t.Fatalf("unexpected status = %d; body = %s", response.Code, response.Body)
				}
			}
			expected := 2
			if sameChallenge {
				expected = 1
			}
			if successes != expected || newAccounts != 1 {
				t.Errorf("successes/new accounts = %d/%d, want %d/1", successes, newAccounts, expected)
			}
			var sessions int
			if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM session").Scan(&sessions); err != nil {
				t.Fatal(err)
			}
			if sessions != expected {
				t.Errorf("sessions = %d, want %d", sessions, expected)
			}
		})
	}
}
