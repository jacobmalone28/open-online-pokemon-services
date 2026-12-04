package handler

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	webSocketReadLimit     = 4096
	webSocketAuthTimeout   = 10 * time.Second
	webSocketIOTimeout     = 5 * time.Second
	webSocketIdleTimeout   = 120 * time.Second
	webSocketSweepInterval = 5 * time.Second
)

type sessionValidation struct {
	expiresAt  time.Time
	hasProfile bool
}

type sessionValidator func(context.Context, [sha256.Size]byte) (sessionValidation, error)

type webSocketSession struct {
	expiresAt    time.Time
	lastActivity time.Time
	cancel       context.CancelFunc
}

// WebSocketHandler owns the lifetime of upgraded connections.
type WebSocketHandler struct {
	validate sessionValidator
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	closing  bool
	active   sync.WaitGroup
	sweeping bool
	sessions map[*webSocketSession]struct{}
}

func NewWebSocketHandler(pool *pgxpool.Pool) *WebSocketHandler {
	return newWebSocketHandler(func(ctx context.Context, hash [sha256.Size]byte) (sessionValidation, error) {
		if pool == nil {
			return sessionValidation{}, errors.New("database pool is nil")
		}
		var result sessionValidation
		err := pool.QueryRow(ctx, `SELECT s.expires_at, p.id IS NOT NULL
			FROM session s
			LEFT JOIN profile p ON p.account_id = s.account_id
			WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > clock_timestamp()`,
			hash[:],
		).Scan(&result.expiresAt, &result.hasProfile)
		if errors.Is(err, pgx.ErrNoRows) {
			return sessionValidation{}, nil
		}
		if err != nil {
			return sessionValidation{}, fmt.Errorf("validate session: %w", err)
		}
		return result, nil
	})
}

func newWebSocketHandler(validate sessionValidator) *WebSocketHandler {
	ctx, cancel := context.WithCancel(context.Background())
	return &WebSocketHandler{validate: validate, ctx: ctx, cancel: cancel, sessions: make(map[*webSocketSession]struct{})}
}

func (h *WebSocketHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	conn.SetReadLimit(webSocketReadLimit)

	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	defer cancel()

	authCtx, authCancel := context.WithTimeout(ctx, webSocketAuthTimeout)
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
	if messageType != websocket.MessageText || json.Unmarshal(data, &auth) != nil || auth.Type != "authenticate" {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "authentication required")
		return
	}
	token, err := base64.RawURLEncoding.DecodeString(auth.Token)
	if err != nil || len(token) != 32 || base64.RawURLEncoding.EncodeToString(token) != auth.Token {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "invalid session")
		return
	}
	hash := sha256.Sum256([]byte(auth.Token))
	expiresAt, valid := h.checkSession(ctx, conn, hash)
	if !valid {
		return
	}
	session := &webSocketSession{expiresAt: expiresAt, lastActivity: time.Now(), cancel: cancel}
	if !h.registerSession(session) {
		return
	}
	defer h.unregisterSession(session)
	if err := writeWebSocket(ctx, conn, webSocketResponse{Type: "authenticated"}); err != nil {
		slog.DebugContext(ctx, "write websocket authentication response", "error", err)
		return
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
		if messageType == websocket.MessageText && isWebSocketHeartbeat(data) {
			if err := writeWebSocket(ctx, conn, webSocketResponse{Type: "pong"}); err != nil {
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

		response := dispatchWebSocketMessage(data)
		if err := writeWebSocket(ctx, conn, response); err != nil {
			slog.DebugContext(ctx, "write websocket response", "error", err)
			return
		}
	}
}

func (h *WebSocketHandler) checkSession(ctx context.Context, conn *websocket.Conn, hash [sha256.Size]byte) (time.Time, bool) {
	queryCtx, cancel := context.WithTimeout(ctx, webSocketIOTimeout)
	defer cancel()
	validation, err := h.validate(queryCtx, hash)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "validate websocket session", "error", err)
			closeWebSocket(conn, websocket.StatusInternalError, "session validation failed")
		}
		return time.Time{}, false
	}
	if validation.expiresAt.IsZero() || !time.Now().Before(validation.expiresAt) {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "invalid session")
		return time.Time{}, false
	}
	if !validation.hasProfile {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "profile required")
		return time.Time{}, false
	}
	return validation.expiresAt, true
}

func (h *WebSocketHandler) registerSession(session *webSocketSession) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return false
	}
	h.sessions[session] = struct{}{}
	if !h.sweeping {
		h.sweeping = true
		h.active.Add(1)
		go h.sweepSessions()
	}
	return true
}

func (h *WebSocketHandler) unregisterSession(session *webSocketSession) {
	h.mu.Lock()
	delete(h.sessions, session)
	h.mu.Unlock()
}

func (h *WebSocketHandler) recordActivity(session *webSocketSession, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.sessions[session]; !ok {
		return false
	}
	session.lastActivity = now
	return true
}

func (h *WebSocketHandler) sweepSessions() {
	defer h.active.Done()
	ticker := time.NewTicker(webSocketSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-h.ctx.Done():
			return
		case now := <-ticker.C:
			h.expireSessions(now)
		}
	}
}

func (h *WebSocketHandler) expireSessions(now time.Time) {
	h.mu.Lock()
	var expired []*webSocketSession
	for session := range h.sessions {
		if !now.Before(session.expiresAt) || now.Sub(session.lastActivity) >= webSocketIdleTimeout {
			delete(h.sessions, session)
			expired = append(expired, session)
		}
	}
	h.mu.Unlock()
	for _, session := range expired {
		session.cancel()
	}
}

func isWebSocketHeartbeat(data []byte) bool {
	var message struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(data, &message) == nil && message.Type == "ping"
}

type webSocketResponse struct {
	Type  string `json:"type"`
	Error string `json:"error,omitempty"`
}

func dispatchWebSocketMessage(data []byte) webSocketResponse {
	var message struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &message); err != nil || message.Type == "" {
		return webSocketResponse{Type: "error", Error: "invalid_message"}
	}
	switch message.Type {
	case "ping":
		return webSocketResponse{Type: "pong"}
	default:
		return webSocketResponse{Type: "error", Error: "unsupported_message_type"}
	}
}

func writeWebSocket(ctx context.Context, conn *websocket.Conn, response webSocketResponse) error {
	data, err := json.Marshal(response)
	if err != nil {
		return fmt.Errorf("encode websocket response: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(ctx, webSocketIOTimeout)
	defer cancel()
	return conn.Write(writeCtx, websocket.MessageText, data)
}

func closeWebSocket(conn *websocket.Conn, status websocket.StatusCode, reason string) {
	if err := conn.Close(status, reason); err != nil && websocket.CloseStatus(err) == -1 {
		slog.Debug("close websocket", "error", err)
	}
}

// Shutdown cancels and waits for all active WebSocket handlers.
func (h *WebSocketHandler) Shutdown() {
	h.mu.Lock()
	h.closing = true
	h.cancel()
	h.mu.Unlock()
	h.active.Wait()
}
