package handler

import (
	"context"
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
)

type testSocialAccount struct {
	id    pgtype.UUID
	token string
}

func createTestSocialAccount(t *testing.T, pool *pgxpool.Pool, keyByte byte, username string) testSocialAccount {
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
	return testSocialAccount{id: accountID, token: token}
}

func socialTestHandler(pool *pgxpool.Pool, webSocket *WebSocketHandler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/friends", FriendHandler(pool, webSocket))
	mux.Handle("DELETE /api/v1/friends/{account_id}", FriendHandler(pool, webSocket))
	mux.Handle("GET /api/v1/friends/requests", FriendRequestHandler(pool, webSocket))
	mux.Handle("POST /api/v1/friends/requests", FriendRequestHandler(pool, webSocket))
	mux.Handle("POST /api/v1/friends/requests/{account_id}/accept", FriendRequestHandler(pool, webSocket))
	mux.Handle("DELETE /api/v1/friends/requests/{account_id}", FriendRequestHandler(pool, webSocket))
	return mux
}

func sendSocialRequest(t *testing.T, handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestFriendRequestLifecycle(t *testing.T) {
	pool := newTestDatabase(t)
	first := createTestSocialAccount(t, pool, 11, "first")
	second := createTestSocialAccount(t, pool, 12, "second")
	handler := socialTestHandler(pool, nil)

	response := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.token, fmt.Sprintf(`{"account_id":%q}`, second.id.String()))
	if response.Code != http.StatusCreated {
		t.Fatalf("send request status = %d; body = %s", response.Code, response.Body)
	}

	response = sendSocialRequest(t, handler, http.MethodGet, "/api/v1/friends/requests", first.token, "")
	var firstRequests friendRequestListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &firstRequests); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || len(firstRequests.Outgoing) != 1 || len(firstRequests.Incoming) != 0 {
		t.Fatalf("sender requests = %d (%+v); body = %s", response.Code, firstRequests, response.Body)
	}

	response = sendSocialRequest(t, handler, http.MethodGet, "/api/v1/friends/requests", second.token, "")
	var secondRequests friendRequestListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &secondRequests); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || len(secondRequests.Incoming) != 1 || len(secondRequests.Outgoing) != 0 {
		t.Fatalf("recipient requests = %d (%+v); body = %s", response.Code, secondRequests, response.Body)
	}

	duplicate := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.token, fmt.Sprintf(`{"account_id":%q}`, second.id.String()))
	if duplicate.Code != http.StatusConflict {
		t.Errorf("duplicate request status = %d, want %d", duplicate.Code, http.StatusConflict)
	}

	acceptPath := fmt.Sprintf("/api/v1/friends/requests/%s/accept", first.id.String())
	response = sendSocialRequest(t, handler, http.MethodPost, acceptPath, second.token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("accept request status = %d; body = %s", response.Code, response.Body)
	}

	for _, account := range []testSocialAccount{first, second} {
		response = sendSocialRequest(t, handler, http.MethodGet, "/api/v1/friends", account.token, "")
		var friends []friendResponse
		if err := json.Unmarshal(response.Body.Bytes(), &friends); err != nil {
			t.Fatal(err)
		}
		if response.Code != http.StatusOK || len(friends) != 1 {
			t.Fatalf("friends for %s = %d (%+v); body = %s", account.id, response.Code, friends, response.Body)
		}
	}

	removePath := fmt.Sprintf("/api/v1/friends/%s", second.id.String())
	response = sendSocialRequest(t, handler, http.MethodDelete, removePath, first.token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("remove friend status = %d; body = %s", response.Code, response.Body)
	}
	response = sendSocialRequest(t, handler, http.MethodDelete, removePath, first.token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("idempotent remove status = %d; body = %s", response.Code, response.Body)
	}
}

func TestFriendReverseRequestAcceptsAndCancellation(t *testing.T) {
	pool := newTestDatabase(t)
	first := createTestSocialAccount(t, pool, 21, "first")
	second := createTestSocialAccount(t, pool, 22, "second")
	third := createTestSocialAccount(t, pool, 23, "third")
	handler := socialTestHandler(pool, nil)

	response := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.token, fmt.Sprintf(`{"account_id":%q}`, second.id.String()))
	if response.Code != http.StatusCreated {
		t.Fatalf("first request status = %d; body = %s", response.Code, response.Body)
	}
	response = sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		second.token, fmt.Sprintf(`{"account_id":%q}`, first.id.String()))
	if response.Code != http.StatusOK {
		t.Fatalf("reverse request status = %d; body = %s", response.Code, response.Body)
	}

	response = sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.token, fmt.Sprintf(`{"account_id":%q}`, third.id.String()))
	if response.Code != http.StatusCreated {
		t.Fatalf("request to third status = %d; body = %s", response.Code, response.Body)
	}
	cancelPath := fmt.Sprintf("/api/v1/friends/requests/%s", third.id.String())
	response = sendSocialRequest(t, handler, http.MethodDelete, cancelPath, first.token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("cancel request status = %d; body = %s", response.Code, response.Body)
	}
	response = sendSocialRequest(t, handler, http.MethodDelete, cancelPath, first.token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("idempotent cancel status = %d; body = %s", response.Code, response.Body)
	}
}

func TestFriendRequestValidation(t *testing.T) {
	pool := newTestDatabase(t)
	account := createTestSocialAccount(t, pool, 31, "trainer")
	handler := socialTestHandler(pool, nil)

	for _, test := range []struct {
		name   string
		body   string
		status int
	}{
		{"invalid JSON", `{`, http.StatusBadRequest},
		{"unknown field", `{"account_id":"00000000-0000-0000-0000-000000000001","extra":true}`, http.StatusBadRequest},
		{"invalid ID", `{"account_id":"nope"}`, http.StatusBadRequest},
		{"self", fmt.Sprintf(`{"account_id":%q}`, account.id.String()), http.StatusBadRequest},
		{"missing account", `{"account_id":"00000000-0000-0000-0000-000000000001"}`, http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
				account.token, test.body)
			if response.Code != test.status {
				t.Errorf("status = %d, want %d; body = %s", response.Code, test.status, response.Body)
			}
		})
	}
}
