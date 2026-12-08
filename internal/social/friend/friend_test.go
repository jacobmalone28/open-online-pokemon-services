package friend

import (
	"bytes"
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

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/identitytest"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime/realtimetest"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/testdb"
)

func socialTestHandler(t *testing.T, pool *pgxpool.Pool) http.Handler {
	t.Helper()
	services := &platform.Services{
		DB:       pool,
		Routes:   http.NewServeMux(),
		Realtime: realtime.New(auth.SessionValidator(pool)),
	}
	t.Cleanup(services.Realtime.Shutdown)
	Register(services)
	return services.Routes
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
	pool := testdb.New(t)
	first := identitytest.CreateAccount(t, pool, 11, "first")
	second := identitytest.CreateAccount(t, pool, 12, "second")
	handler := socialTestHandler(t, pool)

	response := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.Token, fmt.Sprintf(`{"account_id":%q}`, second.ID.String()))
	if response.Code != http.StatusCreated {
		t.Fatalf("send request status = %d; body = %s", response.Code, response.Body)
	}

	response = sendSocialRequest(t, handler, http.MethodGet, "/api/v1/friends/requests", first.Token, "")
	var firstRequests friendRequestListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &firstRequests); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || len(firstRequests.Outgoing) != 1 || len(firstRequests.Incoming) != 0 {
		t.Fatalf("sender requests = %d (%+v); body = %s", response.Code, firstRequests, response.Body)
	}

	response = sendSocialRequest(t, handler, http.MethodGet, "/api/v1/friends/requests", second.Token, "")
	var secondRequests friendRequestListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &secondRequests); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || len(secondRequests.Incoming) != 1 || len(secondRequests.Outgoing) != 0 {
		t.Fatalf("recipient requests = %d (%+v); body = %s", response.Code, secondRequests, response.Body)
	}

	duplicate := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.Token, fmt.Sprintf(`{"account_id":%q}`, second.ID.String()))
	if duplicate.Code != http.StatusConflict {
		t.Errorf("duplicate request status = %d, want %d", duplicate.Code, http.StatusConflict)
	}

	acceptPath := fmt.Sprintf("/api/v1/friends/requests/%s/accept", first.ID.String())
	response = sendSocialRequest(t, handler, http.MethodPost, acceptPath, second.Token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("accept request status = %d; body = %s", response.Code, response.Body)
	}

	for _, account := range []identitytest.Account{first, second} {
		response = sendSocialRequest(t, handler, http.MethodGet, "/api/v1/friends", account.Token, "")
		var friends []friendResponse
		if err := json.Unmarshal(response.Body.Bytes(), &friends); err != nil {
			t.Fatal(err)
		}
		if response.Code != http.StatusOK || len(friends) != 1 {
			t.Fatalf("friends for %s = %d (%+v); body = %s", account.ID, response.Code, friends, response.Body)
		}
	}

	removePath := fmt.Sprintf("/api/v1/friends/%s", second.ID.String())
	response = sendSocialRequest(t, handler, http.MethodDelete, removePath, first.Token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("remove friend status = %d; body = %s", response.Code, response.Body)
	}
	response = sendSocialRequest(t, handler, http.MethodDelete, removePath, first.Token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("idempotent remove status = %d; body = %s", response.Code, response.Body)
	}
}

func TestFriendReverseRequestAcceptsAndCancellation(t *testing.T) {
	pool := testdb.New(t)
	first := identitytest.CreateAccount(t, pool, 21, "first")
	second := identitytest.CreateAccount(t, pool, 22, "second")
	third := identitytest.CreateAccount(t, pool, 23, "third")
	handler := socialTestHandler(t, pool)

	response := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.Token, fmt.Sprintf(`{"account_id":%q}`, second.ID.String()))
	if response.Code != http.StatusCreated {
		t.Fatalf("first request status = %d; body = %s", response.Code, response.Body)
	}
	response = sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		second.Token, fmt.Sprintf(`{"account_id":%q}`, first.ID.String()))
	if response.Code != http.StatusOK {
		t.Fatalf("reverse request status = %d; body = %s", response.Code, response.Body)
	}

	response = sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
		first.Token, fmt.Sprintf(`{"account_id":%q}`, third.ID.String()))
	if response.Code != http.StatusCreated {
		t.Fatalf("request to third status = %d; body = %s", response.Code, response.Body)
	}
	cancelPath := fmt.Sprintf("/api/v1/friends/requests/%s", third.ID.String())
	response = sendSocialRequest(t, handler, http.MethodDelete, cancelPath, first.Token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("cancel request status = %d; body = %s", response.Code, response.Body)
	}
	response = sendSocialRequest(t, handler, http.MethodDelete, cancelPath, first.Token, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("idempotent cancel status = %d; body = %s", response.Code, response.Body)
	}
}

func TestFriendRequestValidation(t *testing.T) {
	pool := testdb.New(t)
	account := identitytest.CreateAccount(t, pool, 31, "trainer")
	handler := socialTestHandler(t, pool)

	for _, test := range []struct {
		name   string
		body   string
		status int
	}{
		{"invalid JSON", `{`, http.StatusBadRequest},
		{"unknown field", `{"account_id":"00000000-0000-0000-0000-000000000001","extra":true}`, http.StatusBadRequest},
		{"invalid ID", `{"account_id":"nope"}`, http.StatusBadRequest},
		{"self", fmt.Sprintf(`{"account_id":%q}`, account.ID.String()), http.StatusBadRequest},
		{"missing account", `{"account_id":"00000000-0000-0000-0000-000000000001"}`, http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := sendSocialRequest(t, handler, http.MethodPost, "/api/v1/friends/requests",
				account.Token, test.body)
			if response.Code != test.status {
				t.Errorf("status = %d, want %d; body = %s", response.Code, test.status, response.Body)
			}
		})
	}
}

func TestPresenceNotifiesFriends(t *testing.T) {
	trainer := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	friend := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	accounts := map[[sha256.Size]byte]pgtype.UUID{}
	tokens := map[pgtype.UUID]string{}
	for i, accountID := range []pgtype.UUID{trainer, friend} {
		token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{byte(i + 1)}, 32))
		accounts[sha256.Sum256([]byte(token))] = accountID
		tokens[accountID] = token
	}
	hub := realtime.New(func(_ context.Context, hash [sha256.Size]byte) (realtime.Session, error) {
		return realtime.Session{AccountID: accounts[hash], ExpiresAt: time.Now().Add(time.Hour), HasProfile: true}, nil
	})
	hub.OnPresence(presenceNotifier(hub, func(_ context.Context, accountID pgtype.UUID) ([]pgtype.UUID, error) {
		if accountID == trainer {
			return []pgtype.UUID{friend}, nil
		}
		return nil, nil
	}))
	connect := func(accountID pgtype.UUID) *websocket.Conn {
		conn := realtimetest.Dial(t, hub)
		realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, tokens[accountID]))
		if got := realtimetest.Read(t, conn); got.Type != "authenticated" {
			t.Fatalf("authentication response = %+v", got)
		}
		return conn
	}

	friendConnection := connect(friend)
	trainerConnection := connect(trainer)
	want := realtimetest.Message{Type: "friend_online", AccountID: trainer.String()}
	if got := realtimetest.Read(t, friendConnection); got != want {
		t.Fatalf("notification = %+v, want %+v", got, want)
	}

	if err := trainerConnection.CloseNow(); err != nil {
		t.Fatal(err)
	}
	want.Type = "friend_offline"
	if got := realtimetest.Read(t, friendConnection); got != want {
		t.Fatalf("notification = %+v, want %+v", got, want)
	}
}
