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
	"github.com/jackc/pgx/v5/pgtype"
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
	accountID  pgtype.UUID
	expiresAt  time.Time
	hasProfile bool
}

type sessionValidator func(context.Context, [sha256.Size]byte) (sessionValidation, error)
type friendLookup func(context.Context, pgtype.UUID) ([]pgtype.UUID, error)

type webSocketSession struct {
	accountID    pgtype.UUID
	conn         *websocket.Conn
	expiresAt    time.Time
	lastActivity time.Time
	cancel       context.CancelFunc
	writeMu      sync.Mutex
	presenceSent bool
}

// WebSocketHandler owns the lifetime of upgraded connections.
type WebSocketHandler struct {
	validate    sessionValidator
	findFriends friendLookup
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	closing     bool
	active      sync.WaitGroup
	sweeping    bool
	sessions    map[*webSocketSession]struct{}
	accounts    map[pgtype.UUID]map[*webSocketSession]struct{}
}

func NewWebSocketHandler(pool *pgxpool.Pool) *WebSocketHandler {
	validate := func(ctx context.Context, hash [sha256.Size]byte) (sessionValidation, error) {
		if pool == nil {
			return sessionValidation{}, errors.New("database pool is nil")
		}
		var result sessionValidation
		err := pool.QueryRow(ctx, `SELECT s.account_id, s.expires_at, p.id IS NOT NULL
			FROM session s
			LEFT JOIN profile p ON p.account_id = s.account_id
			WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > clock_timestamp()`,
			hash[:],
		).Scan(&result.accountID, &result.expiresAt, &result.hasProfile)
		if errors.Is(err, pgx.ErrNoRows) {
			return sessionValidation{}, nil
		}
		if err != nil {
			return sessionValidation{}, fmt.Errorf("validate session: %w", err)
		}
		return result, nil
	}
	findFriends := func(ctx context.Context, accountID pgtype.UUID) ([]pgtype.UUID, error) {
		if pool == nil {
			return nil, errors.New("database pool is nil")
		}
		rows, err := pool.Query(ctx, `SELECT friend_account_id FROM friend WHERE account_id = $1`, accountID)
		if err != nil {
			return nil, fmt.Errorf("find account friends: %w", err)
		}
		defer rows.Close()
		friendIDs := make([]pgtype.UUID, 0)
		for rows.Next() {
			var friendID pgtype.UUID
			if err := rows.Scan(&friendID); err != nil {
				return nil, fmt.Errorf("scan account friend: %w", err)
			}
			friendIDs = append(friendIDs, friendID)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate account friends: %w", err)
		}
		return friendIDs, nil
	}
	return newWebSocketHandlerWithFriends(validate, findFriends)
}

func newWebSocketHandler(validate sessionValidator) *WebSocketHandler {
	return newWebSocketHandlerWithFriends(validate, nil)
}

func newWebSocketHandlerWithFriends(validate sessionValidator, findFriends friendLookup) *WebSocketHandler {
	ctx, cancel := context.WithCancel(context.Background())
	return &WebSocketHandler{
		validate:    validate,
		findFriends: findFriends,
		ctx:         ctx,
		cancel:      cancel,
		sessions:    make(map[*webSocketSession]struct{}),
		accounts:    make(map[pgtype.UUID]map[*webSocketSession]struct{}),
	}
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
	validation, valid := h.checkSession(ctx, conn, hash)
	if !valid {
		return
	}
	session := &webSocketSession{
		accountID:    validation.accountID,
		conn:         conn,
		expiresAt:    validation.expiresAt,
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
	if err := session.write(ctx, webSocketResponse{Type: "authenticated"}); err != nil {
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
		if messageType == websocket.MessageText && isWebSocketHeartbeat(data) {
			if err := session.write(ctx, webSocketResponse{Type: "pong"}); err != nil {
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
		if err := session.write(ctx, response); err != nil {
			slog.DebugContext(ctx, "write websocket response", "error", err)
			return
		}
	}
}

func (h *WebSocketHandler) checkSession(
	ctx context.Context,
	conn *websocket.Conn,
	hash [sha256.Size]byte,
) (sessionValidation, bool) {
	queryCtx, cancel := context.WithTimeout(ctx, webSocketIOTimeout)
	defer cancel()
	validation, err := h.validate(queryCtx, hash)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "validate websocket session", "error", err)
			closeWebSocket(conn, websocket.StatusInternalError, "session validation failed")
		}
		return sessionValidation{}, false
	}
	if validation.expiresAt.IsZero() || !time.Now().Before(validation.expiresAt) {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "invalid session")
		return sessionValidation{}, false
	}
	if !validation.hasProfile {
		closeWebSocket(conn, websocket.StatusPolicyViolation, "profile required")
		return sessionValidation{}, false
	}
	return validation, true
}

func (h *WebSocketHandler) registerSession(session *webSocketSession) (bool, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return false, false
	}
	becameOnline := len(h.accounts[session.accountID]) == 0
	h.sessions[session] = struct{}{}
	accountSessions := h.accounts[session.accountID]
	if accountSessions == nil {
		accountSessions = make(map[*webSocketSession]struct{})
		h.accounts[session.accountID] = accountSessions
	}
	accountSessions[session] = struct{}{}
	if !h.sweeping {
		h.sweeping = true
		h.active.Add(1)
		go h.sweepSessions()
	}
	return true, becameOnline
}

func (h *WebSocketHandler) unregisterSession(session *webSocketSession) (bool, bool) {
	h.mu.Lock()
	offline, removed := h.unregisterSessionLocked(session)
	h.mu.Unlock()
	return offline, removed && offline && session.presenceSent
}

func (h *WebSocketHandler) markPresenceSent(session *webSocketSession) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.sessions[session]; !ok {
		return false
	}
	session.presenceSent = true
	return true
}

func (h *WebSocketHandler) unregisterSessionLocked(session *webSocketSession) (bool, bool) {
	if _, ok := h.sessions[session]; !ok {
		return false, false
	}
	delete(h.sessions, session)
	accountSessions := h.accounts[session.accountID]
	delete(accountSessions, session)
	if len(accountSessions) == 0 {
		delete(h.accounts, session.accountID)
		return true, true
	}
	return false, true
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
	var offlineAccounts []pgtype.UUID
	for session := range h.sessions {
		if !now.Before(session.expiresAt) || now.Sub(session.lastActivity) >= webSocketIdleTimeout {
			offline, removed := h.unregisterSessionLocked(session)
			expired = append(expired, session)
			if removed && offline && session.presenceSent {
				offlineAccounts = append(offlineAccounts, session.accountID)
			}
		}
	}
	h.mu.Unlock()
	for _, session := range expired {
		session.cancel()
	}
	for _, accountID := range offlineAccounts {
		h.notifyPresence(context.WithoutCancel(h.ctx), accountID, false)
	}
}

func isWebSocketHeartbeat(data []byte) bool {
	var message struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(data, &message) == nil && message.Type == "ping"
}

type webSocketResponse struct {
	Type      string `json:"type"`
	AccountID string `json:"account_id,omitempty"`
	Error     string `json:"error,omitempty"`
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

func (s *webSocketSession) write(ctx context.Context, response webSocketResponse) error {
	data, err := json.Marshal(response)
	if err != nil {
		return fmt.Errorf("encode websocket response: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	writeCtx, cancel := context.WithTimeout(ctx, webSocketIOTimeout)
	defer cancel()
	return s.conn.Write(writeCtx, websocket.MessageText, data)
}

func (h *WebSocketHandler) isOnline(accountID pgtype.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.accounts[accountID]) > 0
}

func (h *WebSocketHandler) notifyAccount(ctx context.Context, accountID pgtype.UUID, response webSocketResponse) error {
	h.mu.Lock()
	sessions := make([]*webSocketSession, 0, len(h.accounts[accountID]))
	for session := range h.accounts[accountID] {
		sessions = append(sessions, session)
	}
	h.mu.Unlock()

	var writeErr error
	for _, session := range sessions {
		if err := session.write(ctx, response); err != nil {
			writeErr = errors.Join(writeErr, err)
		}
	}
	return writeErr
}

func (h *WebSocketHandler) notifyPresence(ctx context.Context, accountID pgtype.UUID, online bool) {
	if h.findFriends == nil {
		return
	}
	h.mu.Lock()
	closing := h.closing
	h.mu.Unlock()
	if closing {
		return
	}
	notificationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), webSocketIOTimeout)
	defer cancel()
	friendIDs, err := h.findFriends(notificationCtx, accountID)
	if err != nil {
		slog.ErrorContext(ctx, "find friends for presence notification", "error", err)
		return
	}
	eventType := "friend_offline"
	if online {
		eventType = "friend_online"
	}
	response := webSocketResponse{Type: eventType, AccountID: accountID.String()}
	for _, friendID := range friendIDs {
		if err := h.notifyAccount(notificationCtx, friendID, response); err != nil {
			slog.ErrorContext(ctx, "notify friend presence", "friend_account_id", friendID.String(), "error", err)
		}
	}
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
