package realtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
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
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime/realtimetest"
)

var testToken = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

func validSession(context.Context, [sha256.Size]byte) (Session, error) {
	return Session{
		AccountID:  pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		ExpiresAt:  time.Now().Add(time.Hour),
		HasProfile: true,
	}, nil
}

func TestAuthenticationAndMessages(t *testing.T) {
	var calls atomic.Int32
	expectedHash := sha256.Sum256([]byte(testToken))
	h := New(func(_ context.Context, hash [sha256.Size]byte) (Session, error) {
		if hash != expectedHash {
			return Session{}, errors.New("unexpected token hash")
		}
		calls.Add(1)
		return Session{ExpiresAt: time.Now().Add(time.Hour), HasProfile: true}, nil
	})
	conn := realtimetest.Dial(t, h)
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
	if got := realtimetest.Read(t, conn); got.Type != "authenticated" {
		t.Fatalf("authentication response = %+v", got)
	}
	for _, test := range []struct {
		request  string
		response realtimetest.Message
	}{
		{`{"type":"ping"}`, realtimetest.Message{Type: "pong"}},
		{`{"type":"ping"}` + strings.Repeat(" ", readLimit-len(`{"type":"ping"}`)), realtimetest.Message{Type: "pong"}},
		{`{"type":"future"}`, realtimetest.Message{Type: "error", Error: "unsupported_message_type"}},
		{`{`, realtimetest.Message{Type: "error", Error: "invalid_message"}},
	} {
		realtimetest.Send(t, conn, test.request)
		if got := realtimetest.Read(t, conn); got != test.response {
			t.Errorf("response to %s = %+v, want %+v", test.request, got, test.response)
		}
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("session validations = %d, want 3", got)
	}
}

func TestRejectsAuthentication(t *testing.T) {
	for _, test := range []struct {
		name     string
		message  string
		valid    bool
		validate error
		status   websocket.StatusCode
	}{
		{"missing authentication", `{"type":"ping"}`, true, nil, websocket.StatusPolicyViolation},
		{"malformed token", `{"type":"authenticate","token":"invalid"}`, true, nil, websocket.StatusPolicyViolation},
		{"invalid session", fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken), false, nil, websocket.StatusPolicyViolation},
		{"database failure", fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken), false, errors.New("database unavailable"), websocket.StatusInternalError},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := New(func(context.Context, [sha256.Size]byte) (Session, error) {
				if test.valid {
					return Session{ExpiresAt: time.Now().Add(time.Hour), HasProfile: true}, test.validate
				}
				return Session{}, test.validate
			})
			conn := realtimetest.Dial(t, h)
			realtimetest.Send(t, conn, test.message)
			realtimetest.ExpectClose(t, conn, test.status)
		})
	}
}

func TestRequiresProfile(t *testing.T) {
	h := New(func(context.Context, [sha256.Size]byte) (Session, error) {
		return Session{ExpiresAt: time.Now().Add(time.Hour)}, nil
	})
	conn := realtimetest.Dial(t, h)
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
	realtimetest.ExpectClose(t, conn, websocket.StatusPolicyViolation)
}

func TestRevalidatesBeforeDispatch(t *testing.T) {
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
			h := New(func(context.Context, [sha256.Size]byte) (Session, error) {
				if calls.Add(1) == 1 {
					return Session{ExpiresAt: time.Now().Add(time.Hour), HasProfile: true}, nil
				}
				return Session{}, test.err
			})
			conn := realtimetest.Dial(t, h)
			realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
			realtimetest.Read(t, conn)
			realtimetest.Send(t, conn, `{"type":"ping"}`)
			if got := realtimetest.Read(t, conn); got.Type != "pong" {
				t.Fatalf("heartbeat response = %+v", got)
			}
			realtimetest.Send(t, conn, `{"type":"future"}`)
			realtimetest.ExpectClose(t, conn, test.status)
		})
	}
}

func TestIdleSweep(t *testing.T) {
	h := New(validSession)
	conn := realtimetest.Dial(t, h)
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
	realtimetest.Read(t, conn)

	h.mu.Lock()
	var session *connection
	for active := range h.sessions {
		session = active
	}
	lastActivity := session.lastActivity
	h.mu.Unlock()

	h.expireSessions(lastActivity.Add(idleTimeout - time.Nanosecond))
	realtimetest.Send(t, conn, `{"type":"ping"}`)
	if got := realtimetest.Read(t, conn); got.Type != "pong" {
		t.Fatalf("heartbeat response = %+v", got)
	}

	h.mu.Lock()
	lastActivity = session.lastActivity
	h.mu.Unlock()
	h.expireSessions(lastActivity.Add(idleTimeout))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("idle connection did not close: %v", err)
	}
}

func TestSessionExpiry(t *testing.T) {
	expiry := time.Now().Add(time.Second)
	var calls atomic.Int32
	h := New(func(context.Context, [sha256.Size]byte) (Session, error) {
		calls.Add(1)
		return Session{ExpiresAt: expiry, HasProfile: true}, nil
	})
	conn := realtimetest.Dial(t, h)
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
	realtimetest.Read(t, conn)
	time.Sleep(time.Until(expiry) + 10*time.Millisecond)
	realtimetest.Send(t, conn, `{"type":"ping"}`)
	realtimetest.ExpectClose(t, conn, websocket.StatusPolicyViolation)
	if got := calls.Load(); got != 1 {
		t.Fatalf("session validations = %d, want 1", got)
	}
}

func TestPresenceRegistry(t *testing.T) {
	firstToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	secondToken := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	firstHash := sha256.Sum256([]byte(firstToken))
	secondHash := sha256.Sum256([]byte(secondToken))
	firstAccount := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	secondAccount := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	h := New(func(_ context.Context, hash [sha256.Size]byte) (Session, error) {
		accountID := firstAccount
		if hash == secondHash {
			accountID = secondAccount
		} else if hash != firstHash {
			return Session{}, errors.New("unexpected token hash")
		}
		return Session{
			AccountID:  accountID,
			ExpiresAt:  time.Now().Add(time.Hour),
			HasProfile: true,
		}, nil
	})
	h.OnPresence(func(ctx context.Context, accountID pgtype.UUID, online bool) {
		friend := firstAccount
		if accountID == firstAccount {
			friend = secondAccount
		}
		eventType := "friend_offline"
		if online {
			eventType = "friend_online"
		}
		if err := h.Send(ctx, friend, Message{Type: eventType, AccountID: accountID.String()}); err != nil {
			t.Errorf("send presence: %v", err)
		}
	})

	authenticate := func(token string) *websocket.Conn {
		conn := realtimetest.Dial(t, h)
		realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, token))
		if got := realtimetest.Read(t, conn); got.Type != "authenticated" {
			t.Fatalf("authentication response = %+v", got)
		}
		return conn
	}

	firstConnection := authenticate(firstToken)
	duplicateConnection := authenticate(firstToken)
	otherConnection := authenticate(secondToken)
	if !h.IsOnline(firstAccount) || !h.IsOnline(secondAccount) {
		t.Fatal("authenticated accounts are not online")
	}
	onlineNotification := realtimetest.Message{Type: "friend_online", AccountID: secondAccount.String()}
	for _, conn := range []*websocket.Conn{firstConnection, duplicateConnection} {
		if got := realtimetest.Read(t, conn); got != onlineNotification {
			t.Errorf("online notification = %+v, want %+v", got, onlineNotification)
		}
	}

	notification := realtimetest.Message{Type: "friend_online", AccountID: secondAccount.String()}
	if err := h.Send(context.Background(), firstAccount, notification); err != nil {
		t.Fatal(err)
	}
	for _, conn := range []*websocket.Conn{firstConnection, duplicateConnection} {
		if got := realtimetest.Read(t, conn); got != notification {
			t.Errorf("notification = %+v, want %+v", got, notification)
		}
	}

	if err := firstConnection.CloseNow(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.accounts[firstAccount]) == 1
	})
	if !h.IsOnline(firstAccount) {
		t.Fatal("account went offline while another connection remained")
	}

	if err := duplicateConnection.CloseNow(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return !h.IsOnline(firstAccount) })
	if !h.IsOnline(secondAccount) {
		t.Fatal("closing one account changed another account's presence")
	}
	offlineNotification := realtimetest.Message{Type: "friend_offline", AccountID: firstAccount.String()}
	for {
		got := realtimetest.Read(t, otherConnection)
		if got == offlineNotification {
			break
		}
		if got.Type != "friend_online" || got.AccountID != firstAccount.String() {
			t.Errorf("unexpected notification = %+v, want %+v", got, offlineNotification)
			break
		}
	}
}

func eventually(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSweepClosesExpiredSession(t *testing.T) {
	expiry := time.Now().Add(time.Second)
	h := New(func(context.Context, [sha256.Size]byte) (Session, error) {
		return Session{ExpiresAt: expiry, HasProfile: true}, nil
	})
	conn := realtimetest.Dial(t, h)
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
	realtimetest.Read(t, conn)
	ctx, cancel := context.WithTimeout(context.Background(), sweepInterval+3*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired connection did not close: %v", err)
	}
}

func TestRejectsBinaryAndOversizedMessages(t *testing.T) {
	for _, test := range []struct {
		name        string
		messageType websocket.MessageType
		data        []byte
		status      websocket.StatusCode
	}{
		{"binary", websocket.MessageBinary, []byte("ping"), websocket.StatusUnsupportedData},
		{"oversized", websocket.MessageText, []byte(strings.Repeat("x", readLimit+1)), websocket.StatusMessageTooBig},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := New(validSession)
			conn := realtimetest.Dial(t, h)
			realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
			realtimetest.Read(t, conn)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := conn.Write(ctx, test.messageType, test.data); err != nil {
				t.Fatal(err)
			}
			realtimetest.ExpectClose(t, conn, test.status)
		})
	}
}

func TestOriginAndShutdown(t *testing.T) {
	h := New(validSession)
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
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
	realtimetest.Read(t, conn)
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

func TestRegisteredMessageHandler(t *testing.T) {
	h := New(validSession)
	h.Handle("echo_account", func(_ context.Context, accountID pgtype.UUID, _ []byte) any {
		return Message{Type: "account", AccountID: accountID.String()}
	})
	h.Handle("silent", func(context.Context, pgtype.UUID, []byte) any { return nil })
	conn := realtimetest.Dial(t, h)
	realtimetest.Send(t, conn, fmt.Sprintf(`{"type":"authenticate","token":%q}`, testToken))
	realtimetest.Read(t, conn)

	realtimetest.Send(t, conn, `{"type":"silent"}`)
	realtimetest.Send(t, conn, `{"type":"echo_account"}`)
	want := realtimetest.Message{Type: "account", AccountID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}.String()}
	if got := realtimetest.Read(t, conn); got != want {
		t.Fatalf("response = %+v, want %+v", got, want)
	}

	for _, messageType := range []string{"ping", "authenticate", "echo_account"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Handle(%q) did not panic", messageType)
				}
			}()
			h.Handle(messageType, func(context.Context, pgtype.UUID, []byte) any { return nil })
		}()
	}
}
