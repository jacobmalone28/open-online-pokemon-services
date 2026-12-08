package friend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/profile"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/db"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/httpx"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
)

type friendRequestResponse struct {
	AccountID string    `json:"account_id"`
	Username  string    `json:"username"`
	Icon      string    `json:"icon"`
	CreatedAt time.Time `json:"created_at"`
}

type friendRequestListResponse struct {
	Incoming []friendRequestResponse `json:"incoming"`
	Outgoing []friendRequestResponse `json:"outgoing"`
}

const (
	friendRequestStatusPending  = "pending"
	friendRequestStatusAccepted = "accepted"
)

func friendRequestHandler(pool *pgxpool.Pool, hub *realtime.Hub) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.NoStore(w)

		accountID, ok := profile.Require(w, r, pool)
		if !ok {
			return
		}

		switch r.Method {
		case http.MethodGet:
			listFriendRequests(w, r, pool, accountID)
		case http.MethodPost:
			if r.PathValue("account_id") == "" {
				sendFriendRequest(w, r, pool, hub, accountID)
			} else {
				acceptFriendRequest(w, r, pool, hub, accountID)
			}
		case http.MethodDelete:
			deleteFriendRequest(w, r, pool, accountID)
		default:
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		}
	})
}

func listFriendRequests(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, accountID pgtype.UUID) {
	response := friendRequestListResponse{
		Incoming: make([]friendRequestResponse, 0),
		Outgoing: make([]friendRequestResponse, 0),
	}
	rows, err := pool.Query(r.Context(), `SELECT fr.from_account_id, p.username, p.icon, fr.created_at
		FROM friend_request fr
		JOIN profile p ON p.account_id = fr.from_account_id
		WHERE fr.to_account_id = $1
		ORDER BY fr.created_at, fr.from_account_id`, accountID)
	if err != nil {
		slog.ErrorContext(r.Context(), "list incoming friend requests", "error", err)
		httpx.InternalError(w)
		return
	}
	response.Incoming, err = scanFriendRequests(rows)
	if err != nil {
		slog.ErrorContext(r.Context(), "scan incoming friend requests", "error", err)
		httpx.InternalError(w)
		return
	}

	rows, err = pool.Query(r.Context(), `SELECT fr.to_account_id, p.username, p.icon, fr.created_at
		FROM friend_request fr
		JOIN profile p ON p.account_id = fr.to_account_id
		WHERE fr.from_account_id = $1
		ORDER BY fr.created_at, fr.to_account_id`, accountID)
	if err != nil {
		slog.ErrorContext(r.Context(), "list outgoing friend requests", "error", err)
		httpx.InternalError(w)
		return
	}
	response.Outgoing, err = scanFriendRequests(rows)
	if err != nil {
		slog.ErrorContext(r.Context(), "scan outgoing friend requests", "error", err)
		httpx.InternalError(w)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, response)
}

func scanFriendRequests(rows pgx.Rows) ([]friendRequestResponse, error) {
	defer rows.Close()
	requests := make([]friendRequestResponse, 0)
	for rows.Next() {
		var accountID pgtype.UUID
		var createdAt time.Time
		var request friendRequestResponse
		if err := rows.Scan(&accountID, &request.Username, &request.Icon, &createdAt); err != nil {
			return nil, err
		}
		request.AccountID = accountID.String()
		request.CreatedAt = createdAt
		requests = append(requests, request)
	}
	return requests, rows.Err()
}

func sendFriendRequest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, hub *realtime.Hub, accountID pgtype.UUID) {
	var request struct {
		AccountID string `json:"account_id"`
	}
	if err := httpx.DecodeJSON(w, r, &request); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	targetID, ok := httpx.ParseAccountID(w, request.AccountID)
	if !ok {
		return
	}
	if targetID == accountID {
		http.Error(w, "cannot send a friend request to yourself", http.StatusBadRequest)
		return
	}

	accepted, err := createFriendRequest(r.Context(), pool, accountID, targetID)
	switch {
	case errors.Is(err, errFriendNotFound):
		http.Error(w, "account or profile not found", http.StatusNotFound)
		return
	case errors.Is(err, errFriendConflict):
		http.Error(w, "friend relationship already exists or request is pending", http.StatusConflict)
		return
	case errors.Is(err, errFriendLimit):
		http.Error(w, "friend connection limit reached", http.StatusConflict)
		return
	case err != nil:
		slog.ErrorContext(r.Context(), "send friend request", "error", err)
		httpx.InternalError(w)
		return
	}

	status := http.StatusCreated
	eventType := EventFriendRequest
	statusText := friendRequestStatusPending
	if accepted {
		status = http.StatusOK
		eventType = EventFriendAdded
		statusText = friendRequestStatusAccepted
		notifyEvent(r.Context(), hub, accountID, eventType, targetID)
	}
	notifyEvent(r.Context(), hub, targetID, eventType, accountID)
	httpx.WriteJSON(w, r, status, map[string]string{
		"status":     statusText,
		"account_id": targetID.String(),
	})
}

func createFriendRequest(ctx context.Context, pool *pgxpool.Pool, fromID, toID pgtype.UUID) (bool, error) {
	accepted := false
	err := db.WithTransaction(ctx, pool, func(tx pgx.Tx) error {
		if err := lockSocialAccounts(ctx, tx, fromID, toID); err != nil {
			return err
		}
		var friends bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM friend WHERE account_id = $1 AND friend_account_id = $2
		)`, fromID, toID).Scan(&friends); err != nil {
			return fmt.Errorf("check friendship: %w", err)
		}
		if friends {
			return errFriendConflict
		}

		var existing bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM friend_request WHERE from_account_id = $1 AND to_account_id = $2
		)`, fromID, toID).Scan(&existing); err != nil {
			return fmt.Errorf("check outgoing friend request: %w", err)
		}
		if existing {
			return errFriendConflict
		}

		var reverse bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM friend_request WHERE from_account_id = $1 AND to_account_id = $2
		)`, toID, fromID).Scan(&reverse); err != nil {
			return fmt.Errorf("check incoming friend request: %w", err)
		}
		if reverse {
			if err := ensureFriendLimit(ctx, tx, fromID, toID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM friend_request
				WHERE from_account_id = $1 AND to_account_id = $2`, toID, fromID); err != nil {
				return fmt.Errorf("delete accepted friend request: %w", err)
			}
			if err := insertFriendPair(ctx, tx, fromID, toID); err != nil {
				return err
			}
			accepted = true
			return nil
		}

		if err := ensureRequestLimit(ctx, tx, fromID, toID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO friend_request (from_account_id, to_account_id)
			VALUES ($1, $2)`, fromID, toID); err != nil {
			return fmt.Errorf("insert friend request: %w", err)
		}
		return nil
	})
	return accepted, err
}

func acceptFriendRequest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, hub *realtime.Hub, accountID pgtype.UUID) {
	requesterID, ok := httpx.PathAccountID(w, r)
	if !ok {
		return
	}
	if requesterID == accountID {
		http.Error(w, "cannot accept your own friend request", http.StatusBadRequest)
		return
	}

	err := db.WithTransaction(r.Context(), pool, func(tx pgx.Tx) error {
		if err := lockSocialAccounts(r.Context(), tx, accountID, requesterID); err != nil {
			return err
		}
		command, err := tx.Exec(r.Context(), `DELETE FROM friend_request
			WHERE from_account_id = $1 AND to_account_id = $2`, requesterID, accountID)
		if err != nil {
			return fmt.Errorf("delete friend request: %w", err)
		}
		if command.RowsAffected() == 0 {
			return errFriendNotFound
		}
		if err := ensureFriendLimit(r.Context(), tx, accountID, requesterID); err != nil {
			return err
		}
		return insertFriendPair(r.Context(), tx, accountID, requesterID)
	})
	switch {
	case errors.Is(err, errFriendNotFound):
		http.Error(w, "friend request not found", http.StatusNotFound)
		return
	case errors.Is(err, errFriendLimit):
		http.Error(w, "friend connection limit reached", http.StatusConflict)
		return
	case err != nil:
		slog.ErrorContext(r.Context(), "accept friend request", "error", err)
		httpx.InternalError(w)
		return
	}

	notifyEvent(r.Context(), hub, accountID, EventFriendAdded, requesterID)
	notifyEvent(r.Context(), hub, requesterID, EventFriendAdded, accountID)
	w.WriteHeader(http.StatusNoContent)
}

func deleteFriendRequest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, accountID pgtype.UUID) {
	otherID, ok := httpx.PathAccountID(w, r)
	if !ok {
		return
	}
	if otherID == accountID {
		http.Error(w, "cannot cancel a friend request to yourself", http.StatusBadRequest)
		return
	}
	_, err := pool.Exec(r.Context(), `DELETE FROM friend_request
		WHERE (from_account_id = $1 AND to_account_id = $2)
		   OR (from_account_id = $2 AND to_account_id = $1)`, accountID, otherID)
	if err != nil {
		slog.ErrorContext(r.Context(), "delete friend request", "error", err)
		httpx.InternalError(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func ensureRequestLimit(ctx context.Context, tx pgx.Tx, first, second pgtype.UUID) error {
	var atLimit bool
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM friend_request
			WHERE from_account_id = $1 OR to_account_id = $1) >= $3
		OR
		(SELECT count(*) FROM friend_request
			WHERE from_account_id = $2 OR to_account_id = $2) >= $3`,
		first, second, socialConnectionLimit,
	).Scan(&atLimit); err != nil {
		return fmt.Errorf("check friend request limit: %w", err)
	}
	if atLimit {
		return errFriendLimit
	}
	return nil
}
