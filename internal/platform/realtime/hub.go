// Package realtime owns the WebSocket endpoint: connection lifetime, session
// checks, the message-type registry and server pushes. It knows nothing about
// individual features; they register against a Hub.
package realtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	readLimit     = 4096
	authTimeout   = 10 * time.Second
	ioTimeout     = 5 * time.Second
	idleTimeout   = 120 * time.Second
	sweepInterval = 5 * time.Second
)

// Session is the state of a session token as seen by the identity feature.
type Session struct {
	AccountID  pgtype.UUID
	ExpiresAt  time.Time
	HasProfile bool
}

// SessionValidator looks up a session by the SHA-256 hash of its token. An
// unknown, revoked or expired session is reported as a zero Session.
type SessionValidator func(context.Context, [sha256.Size]byte) (Session, error)

type connection struct {
	accountID    pgtype.UUID
	conn         *websocket.Conn
	expiresAt    time.Time
	lastActivity time.Time
	cancel       context.CancelFunc
	writeMu      sync.Mutex
	presenceSent bool
}

// Hub owns the lifetime of upgraded connections.
type Hub struct {
	validate  SessionValidator
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	closing   bool
	active    sync.WaitGroup
	sweeping  bool
	sessions  map[*connection]struct{}
	accounts  map[pgtype.UUID]map[*connection]struct{}
	handlers  map[string]MessageHandler
	listeners []PresenceListener
}

func New(validate SessionValidator) *Hub {
	ctx, cancel := context.WithCancel(context.Background())
	return &Hub{
		validate: validate,
		ctx:      ctx,
		cancel:   cancel,
		sessions: make(map[*connection]struct{}),
		accounts: make(map[pgtype.UUID]map[*connection]struct{}),
		handlers: make(map[string]MessageHandler),
	}
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		http.Error(w, "server shutting down", http.StatusServiceUnavailable)
		return
	}
	h.active.Add(1)
	h.mu.Unlock()
	defer h.active.Done()

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		slog.DebugContext(r.Context(), "websocket upgrade rejected", "error", err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(readLimit)

	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	defer cancel()

	authCtx, authCancel := context.WithTimeout(ctx, authTimeout)
	messageType, data, err := conn.Read(authCtx)
	authCancel()
	if err != nil {
		slog.DebugContext(ctx, "read websocket authentication", "error", err)
		return
	}
	var auth struct {
		Type  string `json:"type"`
		Token string `json:"token"`
	}
	if messageType != websocket.MessageText || json.Unmarshal(data, &auth) != nil || auth.Type != MessageTypeAuthenticate {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "authentication required")
		return
	}
	token, err := base64.RawURLEncoding.DecodeString(auth.Token)
	if err != nil || len(token) != sha256.Size || base64.RawURLEncoding.EncodeToString(token) != auth.Token {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "invalid session")
		return
	}
	hash := sha256.Sum256([]byte(auth.Token))
	validation, valid := h.checkSession(ctx, conn, hash)
	if !valid {
		return
	}
	session := &connection{
		accountID:    validation.AccountID,
		conn:         conn,
		expiresAt:    validation.ExpiresAt,
		lastActivity: time.Now(),
		cancel:       cancel,
	}
	registered, becameOnline := h.registerSession(session)
	if !registered {
		return
	}
	defer func() {
		_, notify := h.unregisterSession(session)
		if notify {
			h.notifyPresence(ctx, session.accountID, false)
		}
	}()
	if err := session.write(ctx, Message{Type: MessageTypeAuthenticated}); err != nil {
		slog.DebugContext(ctx, "write websocket authentication response", "error", err)
		return
	}
	if h.markPresenceSent(session) && becameOnline {
		h.notifyPresence(ctx, session.accountID, true)
	}

	for {
		messageType, data, err = conn.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == -1 && ctx.Err() == nil {
				slog.DebugContext(ctx, "read websocket message", "error", err)
			}
			return
		}
		now := time.Now()
		if !h.recordActivity(session, now) {
			return
		}
		if !now.Before(session.expiresAt) {
			closeWebSocket(conn, websocket.StatusPolicyViolation, "invalid session")
			return
		}
		if messageType == websocket.MessageText && isHeartbeat(data) {
			if err := session.write(ctx, Message{Type: MessageTypePong}); err != nil {
				slog.DebugContext(ctx, "write websocket heartbeat response", "error", err)
				return
			}
			continue
		}
		if _, valid := h.checkSession(ctx, conn, hash); !valid {
			return
		}
		if messageType != websocket.MessageText {
			closeWebSocket(conn, websocket.StatusUnsupportedData, "text messages required")
			return
		}

		response := h.dispatch(ctx, session.accountID, data)
		if response == nil {
			continue
		}
		if err := session.write(ctx, response); err != nil {
			slog.DebugContext(ctx, "write websocket response", "error", err)
			return
		}
	}
}

func (h *Hub) checkSession(
	ctx context.Context,
	conn *websocket.Conn,
	hash [sha256.Size]byte,
) (Session, bool) {
	queryCtx, cancel := context.WithTimeout(ctx, ioTimeout)
	defer cancel()
	validation, err := h.validate(queryCtx, hash)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "validate websocket session", "error", err)
			closeWebSocket(conn, websocket.StatusInternalError, "session validation failed")
		}
		return Session{}, false
	}
	if validation.ExpiresAt.IsZero() || !time.Now().Before(validation.ExpiresAt) {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "invalid session")
		return Session{}, false
	}
	if !validation.HasProfile {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "profile required")
		return Session{}, false
	}
	return validation, true
}

func (s *connection) write(ctx context.Context, message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode websocket response: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	writeCtx, cancel := context.WithTimeout(ctx, ioTimeout)
	defer cancel()
	return s.conn.Write(writeCtx, websocket.MessageText, data)
}

func closeWebSocket(conn *websocket.Conn, status websocket.StatusCode, reason string) {
	if err := conn.Close(status, reason); err != nil && websocket.CloseStatus(err) == -1 {
		slog.Debug("close websocket", "error", err)
	}
}

// Shutdown closes every connection and waits for their handlers to finish.
func (h *Hub) Shutdown() {
	h.mu.Lock()
	h.closing = true
	h.cancel()
	h.mu.Unlock()
	h.active.Wait()
}
