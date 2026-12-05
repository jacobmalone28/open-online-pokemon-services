package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgtype"
)

var testWebSocketToken = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

func validWebSocketSession(context.Context, [sha256.Size]byte) (sessionValidation, error) {
	return sessionValidation{
		accountID:  pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		expiresAt:  time.Now().Add(time.Hour),
		hasProfile: true,
	}, nil
}

func dialTestWebSocket(t *testing.T, h *WebSocketHandler) *websocket.Conn {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	t.Cleanup(h.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func sendTestWebSocket(t *testing.T, conn *websocket.Conn, data string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte(data)); err != nil {
		t.Fatal(err)
	}
}

func readTestWebSocket(t *testing.T, conn *websocket.Conn) webSocketResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var response webSocketResponse
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func expectWebSocketClose(t *testing.T, conn *websocket.Conn, status websocket.StatusCode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := conn.Read(ctx)
	if got := websocket.CloseStatus(err); got != status {
		t.Fatalf("close status = %v, want %v; error: %v", got, status, err)
	}
}

func TestWebSocketAuthenticationAndMessages(t *testing.T) {
	var calls atomic.Int32
	expectedHash := sha256.Sum256([]byte(testWebSocketToken))
	h := newWebSocketHandler(func(_ context.Context, hash [sha256.Size]byte) (sessionValidation, error) {
		if hash != expectedHash {
			return sessionValidation{}, errors.New("unexpected token hash")
		}
		calls.Add(1)
		return sessionValidation{expiresAt: time.Now().Add(time.Hour), hasProfile: true}, nil
	})
	conn := dialTestWebSocket(t, h)
	sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
	if got := readTestWebSocket(t, conn); got.Type != "authenticated" {
		t.Fatalf("authentication response = %+v", got)
	}
	for _, test := range []struct {
		request  string
		response webSocketResponse
	}{
		{`{"type":"ping"}`, webSocketResponse{Type: "pong"}},
		{`{"type":"ping"}` + strings.Repeat(" ", webSocketReadLimit-len(`{"type":"ping"}`)), webSocketResponse{Type: "pong"}},
		{`{"type":"future"}`, webSocketResponse{Type: "error", Error: "unsupported_message_type"}},
		{`{`, webSocketResponse{Type: "error", Error: "invalid_message"}},
	} {
		sendTestWebSocket(t, conn, test.request)
		if got := readTestWebSocket(t, conn); got != test.response {
			t.Errorf("response to %s = %+v, want %+v", test.request, got, test.response)
		}
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("session validations = %d, want 3", got)
	}
}

func TestWebSocketRejectsAuthentication(t *testing.T) {
	for _, test := range []struct {
		name     string
		message  string
		valid    bool
		validate error
		status   websocket.StatusCode
	}{
		{"missing authentication", `{"type":"ping"}`, true, nil, websocket.StatusPolicyViolation},
		{"malformed token", `{"type":"authenticate","token":"invalid"}`, true, nil, websocket.StatusPolicyViolation},
		{"invalid session", fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken), false, nil, websocket.StatusPolicyViolation},
		{"database failure", fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken), false, errors.New("database unavailable"), websocket.StatusInternalError},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newWebSocketHandler(func(context.Context, [sha256.Size]byte) (sessionValidation, error) {
				if test.valid {
					return sessionValidation{expiresAt: time.Now().Add(time.Hour), hasProfile: true}, test.validate
				}
				return sessionValidation{}, test.validate
			})
			conn := dialTestWebSocket(t, h)
			sendTestWebSocket(t, conn, test.message)
			expectWebSocketClose(t, conn, test.status)
		})
	}
}

func TestWebSocketRequiresProfile(t *testing.T) {
	h := newWebSocketHandler(func(context.Context, [sha256.Size]byte) (sessionValidation, error) {
		return sessionValidation{expiresAt: time.Now().Add(time.Hour)}, nil
	})
	conn := dialTestWebSocket(t, h)
	sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
	expectWebSocketClose(t, conn, websocket.StatusPolicyViolation)
}

func TestWebSocketRevalidatesBeforeDispatch(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		status websocket.StatusCode
	}{
		{"revoked", nil, websocket.StatusPolicyViolation},
		{"database failure", errors.New("database unavailable"), websocket.StatusInternalError},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			h := newWebSocketHandler(func(context.Context, [sha256.Size]byte) (sessionValidation, error) {
				if calls.Add(1) == 1 {
					return sessionValidation{expiresAt: time.Now().Add(time.Hour), hasProfile: true}, nil
				}
				return sessionValidation{}, test.err
			})
			conn := dialTestWebSocket(t, h)
			sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
			readTestWebSocket(t, conn)
			sendTestWebSocket(t, conn, `{"type":"ping"}`)
			if got := readTestWebSocket(t, conn); got.Type != "pong" {
				t.Fatalf("heartbeat response = %+v", got)
			}
			sendTestWebSocket(t, conn, `{"type":"future"}`)
			expectWebSocketClose(t, conn, test.status)
		})
	}
}

func TestWebSocketIdleSweep(t *testing.T) {
	h := newWebSocketHandler(validWebSocketSession)
	conn := dialTestWebSocket(t, h)
	sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
	readTestWebSocket(t, conn)

	h.mu.Lock()
	var session *webSocketSession
	for active := range h.sessions {
		session = active
	}
	lastActivity := session.lastActivity
	h.mu.Unlock()

	h.expireSessions(lastActivity.Add(webSocketIdleTimeout - time.Nanosecond))
	sendTestWebSocket(t, conn, `{"type":"ping"}`)
	if got := readTestWebSocket(t, conn); got.Type != "pong" {
		t.Fatalf("heartbeat response = %+v", got)
	}

	h.mu.Lock()
	lastActivity = session.lastActivity
	h.mu.Unlock()
	h.expireSessions(lastActivity.Add(webSocketIdleTimeout))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("idle connection did not close: %v", err)
	}
}

func TestWebSocketSessionExpiry(t *testing.T) {
	expiry := time.Now().Add(time.Second)
	var calls atomic.Int32
	h := newWebSocketHandler(func(context.Context, [sha256.Size]byte) (sessionValidation, error) {
		calls.Add(1)
		return sessionValidation{expiresAt: expiry, hasProfile: true}, nil
	})
	conn := dialTestWebSocket(t, h)
	sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
	readTestWebSocket(t, conn)
	time.Sleep(time.Until(expiry) + 10*time.Millisecond)
	sendTestWebSocket(t, conn, `{"type":"ping"}`)
	expectWebSocketClose(t, conn, websocket.StatusPolicyViolation)
	if got := calls.Load(); got != 1 {
		t.Fatalf("session validations = %d, want 1", got)
	}
}

func TestWebSocketPresenceRegistry(t *testing.T) {
	firstToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	secondToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	firstHash := sha256.Sum256([]byte(firstToken))
	secondHash := sha256.Sum256([]byte(secondToken))
	firstAccount := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	secondAccount := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	h := newWebSocketHandlerWithFriends(func(_ context.Context, hash [sha256.Size]byte) (sessionValidation, error) {
		accountID := firstAccount
		if hash == secondHash {
			accountID = secondAccount
		} else if hash != firstHash {
			return sessionValidation{}, errors.New("unexpected token hash")
		}
		return sessionValidation{
			accountID:  accountID,
			expiresAt:  time.Now().Add(time.Hour),
			hasProfile: true,
		}, nil
	}, func(_ context.Context, accountID pgtype.UUID) ([]pgtype.UUID, error) {
		if accountID == firstAccount {
			return []pgtype.UUID{secondAccount}, nil
		}
		return []pgtype.UUID{firstAccount}, nil
	})

	authenticate := func(token string) *websocket.Conn {
		conn := dialTestWebSocket(t, h)
		sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, token))
		if got := readTestWebSocket(t, conn); got.Type != "authenticated" {
			t.Fatalf("authentication response = %+v", got)
		}
		return conn
	}

	firstConnection := authenticate(firstToken)
	duplicateConnection := authenticate(firstToken)
	otherConnection := authenticate(secondToken)
	if !h.isOnline(firstAccount) || !h.isOnline(secondAccount) {
		t.Fatal("authenticated accounts are not online")
	}
	onlineNotification := webSocketResponse{Type: "friend_online", AccountID: secondAccount.String()}
	for _, conn := range []*websocket.Conn{firstConnection, duplicateConnection} {
		if got := readTestWebSocket(t, conn); got != onlineNotification {
			t.Errorf("online notification = %+v, want %+v", got, onlineNotification)
		}
	}

	notification := webSocketResponse{Type: "friend_online", AccountID: secondAccount.String()}
	if err := h.notifyAccount(context.Background(), firstAccount, notification); err != nil {
		t.Fatal(err)
	}
	for _, conn := range []*websocket.Conn{firstConnection, duplicateConnection} {
		if got := readTestWebSocket(t, conn); got != notification {
			t.Errorf("notification = %+v, want %+v", got, notification)
		}
	}

	if err := firstConnection.CloseNow(); err != nil {
		t.Fatal(err)
	}
	eventuallyWebSocketCondition(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.accounts[firstAccount]) == 1
	})
	if !h.isOnline(firstAccount) {
		t.Fatal("account went offline while another connection remained")
	}

	if err := duplicateConnection.CloseNow(); err != nil {
		t.Fatal(err)
	}
	eventuallyWebSocketCondition(t, func() bool { return !h.isOnline(firstAccount) })
	if !h.isOnline(secondAccount) {
		t.Fatal("closing one account changed another account's presence")
	}
	offlineNotification := webSocketResponse{Type: "friend_offline", AccountID: firstAccount.String()}
	for {
		got := readTestWebSocket(t, otherConnection)
		if got == offlineNotification {
			break
		}
		if got.Type != "friend_online" || got.AccountID != firstAccount.String() {
			t.Errorf("unexpected notification = %+v, want %+v", got, offlineNotification)
			break
		}
	}
}

func eventuallyWebSocketCondition(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWebSocketSweepClosesExpiredSession(t *testing.T) {
	expiry := time.Now().Add(time.Second)
	h := newWebSocketHandler(func(context.Context, [sha256.Size]byte) (sessionValidation, error) {
		return sessionValidation{expiresAt: expiry, hasProfile: true}, nil
	})
	conn := dialTestWebSocket(t, h)
	sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
	readTestWebSocket(t, conn)
	ctx, cancel := context.WithTimeout(context.Background(), webSocketSweepInterval+3*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired connection did not close: %v", err)
	}
}

func TestWebSocketRejectsBinaryAndOversizedMessages(t *testing.T) {
	for _, test := range []struct {
		name        string
		messageType websocket.MessageType
		data        []byte
		status      websocket.StatusCode
	}{
		{"binary", websocket.MessageBinary, []byte("ping"), websocket.StatusUnsupportedData},
		{"oversized", websocket.MessageText, []byte(strings.Repeat("x", webSocketReadLimit+1)), websocket.StatusMessageTooBig},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newWebSocketHandler(validWebSocketSession)
			conn := dialTestWebSocket(t, h)
			sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
			readTestWebSocket(t, conn)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := conn.Write(ctx, test.messageType, test.data); err != nil {
				t.Fatal(err)
			}
			expectWebSocketClose(t, conn, test.status)
		})
	}
}

func TestWebSocketOriginAndShutdown(t *testing.T) {
	h := newWebSocketHandler(validWebSocketSession)
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	header := http.Header{"Origin": []string{"https://untrusted.example"}}
	_, response, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: header})
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin upgrade: response = %v, error = %v", response, err)
	}
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testWebSocketToken))
	readTestWebSocket(t, conn)
	h.Shutdown()
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("connection remained open after shutdown")
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("shutdown status = %d", recorder.Code)
	}
}

func TestWebSocketSessionDatabase(t *testing.T) {
	for _, change := range []string{"revoke", "expire", "delete"} {
		t.Run(change, func(t *testing.T) {
			pool := newTestDatabase(t)
			challengeID, signature := createSignedChallenge(t, pool, newSigningKey(t))
			response := sendCompletion(pool, challengeID, signature)
			if response.Code != http.StatusOK {
				t.Fatalf("authentication status = %d; body = %s", response.Code, response.Body)
			}
			var session completeResponse
			if err := json.Unmarshal(response.Body.Bytes(), &session); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(context.Background(),
				`INSERT INTO profile (account_id, username, icon) VALUES ($1, 'trainer', 'default')`,
				session.AccountID,
			); err != nil {
				t.Fatal(err)
			}
			conn := dialTestWebSocket(t, NewWebSocketHandler(pool))
			sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, session.AccessToken))
			if got := readTestWebSocket(t, conn); got.Type != "authenticated" {
				t.Fatalf("response = %+v", got)
			}
			hash := sha256.Sum256([]byte(session.AccessToken))
			queries := map[string]string{
				"revoke": "UPDATE session SET revoked_at = clock_timestamp() WHERE token_hash = $1",
				"expire": "UPDATE session SET expires_at = clock_timestamp() WHERE token_hash = $1",
				"delete": "DELETE FROM session WHERE token_hash = $1",
			}
			if _, err := pool.Exec(context.Background(), queries[change], hash[:]); err != nil {
				t.Fatal(err)
			}
			sendTestWebSocket(t, conn, `{"type":"ping"}`)
			if got := readTestWebSocket(t, conn); got.Type != "pong" {
				t.Fatalf("heartbeat response = %+v", got)
			}
			sendTestWebSocket(t, conn, `{"type":"future"}`)
			expectWebSocketClose(t, conn, websocket.StatusPolicyViolation)

			conn = dialTestWebSocket(t, NewWebSocketHandler(pool))
			sendTestWebSocket(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, session.AccessToken))
			expectWebSocketClose(t, conn, websocket.StatusPolicyViolation)
		})
	}
}
