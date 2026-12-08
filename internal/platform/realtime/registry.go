package realtime

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// PresenceListener is told when an account's first connection authenticates
// and when its last connection closes. ctx outlives the triggering connection
// and carries a short deadline.
type PresenceListener func(ctx context.Context, accountID pgtype.UUID, online bool)

// OnPresence adds a presence listener. Call it before the hub serves requests.
func (h *Hub) OnPresence(listener PresenceListener) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listeners = append(h.listeners, listener)
}

func (h *Hub) registerSession(session *connection) (bool, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return false, false
	}
	becameOnline := len(h.accounts[session.accountID]) == 0
	h.sessions[session] = struct{}{}
	accountSessions := h.accounts[session.accountID]
	if accountSessions == nil {
		accountSessions = make(map[*connection]struct{})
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

func (h *Hub) unregisterSession(session *connection) (bool, bool) {
	h.mu.Lock()
	offline, removed := h.unregisterSessionLocked(session)
	h.mu.Unlock()
	return offline, removed && offline && session.presenceSent
}

func (h *Hub) markPresenceSent(session *connection) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.sessions[session]; !ok {
		return false
	}
	session.presenceSent = true
	return true
}

func (h *Hub) unregisterSessionLocked(session *connection) (bool, bool) {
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

func (h *Hub) recordActivity(session *connection, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.sessions[session]; !ok {
		return false
	}
	session.lastActivity = now
	return true
}

func (h *Hub) sweepSessions() {
	defer h.active.Done()
	ticker := time.NewTicker(sweepInterval)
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

func (h *Hub) expireSessions(now time.Time) {
	h.mu.Lock()
	var expired []*connection
	var offlineAccounts []pgtype.UUID
	for session := range h.sessions {
		if !now.Before(session.expiresAt) || now.Sub(session.lastActivity) >= idleTimeout {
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

// IsOnline reports whether the account has an authenticated connection.
func (h *Hub) IsOnline(accountID pgtype.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.accounts[accountID]) > 0
}

// Send pushes message, any JSON-encodable value with a "type" field, to every
// connection of the account. Sending to an offline account is not an error.
func (h *Hub) Send(ctx context.Context, accountID pgtype.UUID, message any) error {
	h.mu.Lock()
	sessions := make([]*connection, 0, len(h.accounts[accountID]))
	for session := range h.accounts[accountID] {
		sessions = append(sessions, session)
	}
	h.mu.Unlock()

	var writeErr error
	for _, session := range sessions {
		if err := session.write(ctx, message); err != nil {
			writeErr = errors.Join(writeErr, err)
		}
	}
	return writeErr
}

func (h *Hub) notifyPresence(ctx context.Context, accountID pgtype.UUID, online bool) {
	h.mu.Lock()
	closing := h.closing
	listeners := h.listeners
	h.mu.Unlock()
	if closing || len(listeners) == 0 {
		return
	}
	notificationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ioTimeout)
	defer cancel()
	for _, listener := range listeners {
		listener(notificationCtx, accountID, online)
	}
}
