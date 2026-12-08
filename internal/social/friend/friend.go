// Package friend implements friendships, friend requests and the presence
// events friends receive about each other.
package friend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/profile"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/httpx"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
)

const socialConnectionLimit = 200

var (
	errFriendConflict = errors.New("friend relationship conflicts with existing state")
	errFriendNotFound = errors.New("friend relationship not found")
	errFriendLimit    = errors.New("friend connection limit reached")
)

type friendResponse struct {
	AccountID string `json:"account_id"`
	Username  string `json:"username"`
	Icon      string `json:"icon"`
	Online    bool   `json:"online"`
}

func Register(s *platform.Services) {
	friends := friendHandler(s.DB, s.Realtime)
	s.Routes.Handle("GET /api/v1/friends", friends)
	s.Routes.Handle("DELETE /api/v1/friends/{account_id}", friends)

	requests := friendRequestHandler(s.DB, s.Realtime)
	s.Routes.Handle("GET /api/v1/friends/requests", requests)
	s.Routes.Handle("POST /api/v1/friends/requests", requests)
	s.Routes.Handle("POST /api/v1/friends/requests/{account_id}/accept", requests)
	s.Routes.Handle("DELETE /api/v1/friends/requests/{account_id}", requests)

	s.Realtime.OnPresence(presenceNotifier(s.Realtime, friendIDs(s.DB)))
}

func friendHandler(pool *pgxpool.Pool, hub *realtime.Hub) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.NoStore(w)

		accountID, ok := profile.Require(w, r, pool)
		if !ok {
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/friends":
			listFriends(w, r, pool, hub, accountID)
		case r.Method == http.MethodDelete && r.URL.Path != "/api/v1/friends":
			removeFriend(w, r, pool, hub, accountID)
		default:
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		}
	})
}

func listFriends(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, hub *realtime.Hub, accountID pgtype.UUID) {
	rows, err := pool.Query(r.Context(), `SELECT f.friend_account_id, p.username, p.icon
		FROM friend f
		JOIN profile p ON p.account_id = f.friend_account_id
		WHERE f.account_id = $1
		ORDER BY lower(p.username), p.id`, accountID)
	if err != nil {
		slog.ErrorContext(r.Context(), "list friends", "error", err)
		httpx.InternalError(w)
		return
	}
	defer rows.Close()

	friends := make([]friendResponse, 0)
	for rows.Next() {
		var friendID pgtype.UUID
		var friend friendResponse
		if err := rows.Scan(&friendID, &friend.Username, &friend.Icon); err != nil {
			slog.ErrorContext(r.Context(), "scan friend", "error", err)
			httpx.InternalError(w)
			return
		}
		friend.AccountID = friendID.String()
		friend.Online = hub.IsOnline(friendID)
		friends = append(friends, friend)
	}
	if err := rows.Err(); err != nil {
		slog.ErrorContext(r.Context(), "iterate friends", "error", err)
		httpx.InternalError(w)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, friends)
}

func removeFriend(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, hub *realtime.Hub, accountID pgtype.UUID) {
	friendID, ok := httpx.PathAccountID(w, r)
	if !ok {
		return
	}
	if friendID == accountID {
		http.Error(w, "cannot remove yourself as a friend", http.StatusBadRequest)
		return
	}
	command, err := pool.Exec(r.Context(), `DELETE FROM friend
		WHERE (account_id = $1 AND friend_account_id = $2)
		   OR (account_id = $2 AND friend_account_id = $1)`, accountID, friendID)
	if err != nil {
		slog.ErrorContext(r.Context(), "remove friend", "error", err)
		httpx.InternalError(w)
		return
	}
	if command.RowsAffected() > 0 {
		notifyEvent(r.Context(), hub, accountID, EventFriendRemoved, friendID)
		notifyEvent(r.Context(), hub, friendID, EventFriendRemoved, accountID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func lockSocialAccounts(ctx context.Context, tx pgx.Tx, first, second pgtype.UUID) error {
	rows, err := tx.Query(ctx, `SELECT a.id
		FROM account a
		JOIN profile p ON p.account_id = a.id
		WHERE a.id = $1 OR a.id = $2
		ORDER BY a.id
		FOR UPDATE OF a`, first, second)
	if err != nil {
		return fmt.Errorf("lock friend accounts: %w", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var accountID pgtype.UUID
		if err := rows.Scan(&accountID); err != nil {
			return fmt.Errorf("scan friend account: %w", err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate friend accounts: %w", err)
	}
	if count != 2 {
		return errFriendNotFound
	}
	return nil
}

func ensureFriendLimit(ctx context.Context, tx pgx.Tx, first, second pgtype.UUID) error {
	var atLimit bool
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM friend WHERE account_id = $1) >= $3
		OR (SELECT count(*) FROM friend WHERE account_id = $2) >= $3`,
		first, second, socialConnectionLimit,
	).Scan(&atLimit); err != nil {
		return fmt.Errorf("check friend limit: %w", err)
	}
	if atLimit {
		return errFriendLimit
	}
	return nil
}

func insertFriendPair(ctx context.Context, tx pgx.Tx, first, second pgtype.UUID) error {
	if _, err := tx.Exec(ctx, `INSERT INTO friend (account_id, friend_account_id)
		VALUES ($1, $2), ($2, $1)`, first, second); err != nil {
		return fmt.Errorf("insert friend pair: %w", err)
	}
	return nil
}
