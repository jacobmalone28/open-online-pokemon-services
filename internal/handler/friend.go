package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/db"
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

func FriendHandler(pool *pgxpool.Pool, webSocket *WebSocketHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")

		accountID, ok := authenticateSocialRequest(w, r, pool)
		if !ok {
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/friends":
			listFriends(w, r, pool, webSocket, accountID)
		case r.Method == http.MethodDelete && r.URL.Path != "/api/v1/friends":
			removeFriend(w, r, pool, webSocket, accountID)
		default:
			http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		}
	})
}

func FriendRequestHandler(pool *pgxpool.Pool, webSocket *WebSocketHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")

		accountID, ok := authenticateSocialRequest(w, r, pool)
		if !ok {
			return
		}

		switch r.Method {
		case http.MethodGet:
			listFriendRequests(w, r, pool, accountID)
		case http.MethodPost:
			if r.PathValue("account_id") == "" {
				sendFriendRequest(w, r, pool, webSocket, accountID)
			} else {
				acceptFriendRequest(w, r, pool, webSocket, accountID)
			}
		case http.MethodDelete:
			deleteFriendRequest(w, r, pool, accountID)
		default:
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		}
	})
}

func authenticateSocialRequest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) (pgtype.UUID, bool) {
	token, err := bearerSessionToken(r)
	if err != nil {
		unauthorized(w)
		return pgtype.UUID{}, false
	}
	accountID, _, err := authenticateSession(r.Context(), pool, token)
	if errors.Is(err, errInvalidSession) {
		unauthorized(w)
		return pgtype.UUID{}, false
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "authenticate social request", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return pgtype.UUID{}, false
	}
	var hasProfile bool
	if err := pool.QueryRow(r.Context(), `SELECT EXISTS (
		SELECT 1 FROM profile WHERE account_id = $1
	)`, accountID).Scan(&hasProfile); err != nil {
		slog.ErrorContext(r.Context(), "check social profile", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return pgtype.UUID{}, false
	}
	if !hasProfile {
		http.Error(w, "profile required", http.StatusForbidden)
		return pgtype.UUID{}, false
	}
	return accountID, true
}

func listFriends(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, webSocket *WebSocketHandler, accountID pgtype.UUID) {
	rows, err := pool.Query(r.Context(), `SELECT f.friend_account_id, p.username, p.icon
		FROM friend f
		JOIN profile p ON p.account_id = f.friend_account_id
		WHERE f.account_id = $1
		ORDER BY lower(p.username), p.id`, accountID)
	if err != nil {
		slog.ErrorContext(r.Context(), "list friends", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	friends := make([]friendResponse, 0)
	for rows.Next() {
		var friendID pgtype.UUID
		var friend friendResponse
		if err := rows.Scan(&friendID, &friend.Username, &friend.Icon); err != nil {
			slog.ErrorContext(r.Context(), "scan friend", "error", err)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		friend.AccountID = friendID.String()
		friend.Online = webSocket != nil && webSocket.isOnline(friendID)
		friends = append(friends, friend)
	}
	if err := rows.Err(); err != nil {
		slog.ErrorContext(r.Context(), "iterate friends", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, http.StatusOK, friends)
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
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	response.Incoming, err = scanFriendRequests(rows)
	if err != nil {
		slog.ErrorContext(r.Context(), "scan incoming friend requests", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	rows, err = pool.Query(r.Context(), `SELECT fr.to_account_id, p.username, p.icon, fr.created_at
		FROM friend_request fr
		JOIN profile p ON p.account_id = fr.to_account_id
		WHERE fr.from_account_id = $1
		ORDER BY fr.created_at, fr.to_account_id`, accountID)
	if err != nil {
		slog.ErrorContext(r.Context(), "list outgoing friend requests", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	response.Outgoing, err = scanFriendRequests(rows)
	if err != nil {
		slog.ErrorContext(r.Context(), "scan outgoing friend requests", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, http.StatusOK, response)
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

func sendFriendRequest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, webSocket *WebSocketHandler, accountID pgtype.UUID) {
	var request struct {
		AccountID string `json:"account_id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	targetID, ok := parseSocialAccountID(w, request.AccountID)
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
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	status := http.StatusCreated
	eventType := "friend_request"
	statusText := "pending"
	if accepted {
		status = http.StatusOK
		eventType = "friend_added"
		statusText = "accepted"
		notifySocialEvent(r.Context(), webSocket, accountID, eventType, targetID)
	}
	notifySocialEvent(r.Context(), webSocket, targetID, eventType, accountID)
	writeJSON(w, r, status, map[string]string{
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

func acceptFriendRequest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, webSocket *WebSocketHandler, accountID pgtype.UUID) {
	requesterID, ok := pathSocialAccountID(w, r)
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
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	notifySocialEvent(r.Context(), webSocket, accountID, "friend_added", requesterID)
	notifySocialEvent(r.Context(), webSocket, requesterID, "friend_added", accountID)
	w.WriteHeader(http.StatusNoContent)
}

func deleteFriendRequest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, accountID pgtype.UUID) {
	otherID, ok := pathSocialAccountID(w, r)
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
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func removeFriend(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, webSocket *WebSocketHandler, accountID pgtype.UUID) {
	friendID, ok := pathSocialAccountID(w, r)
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
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if command.RowsAffected() > 0 {
		notifySocialEvent(r.Context(), webSocket, accountID, "friend_removed", friendID)
		notifySocialEvent(r.Context(), webSocket, friendID, "friend_removed", accountID)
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

func insertFriendPair(ctx context.Context, tx pgx.Tx, first, second pgtype.UUID) error {
	if _, err := tx.Exec(ctx, `INSERT INTO friend (account_id, friend_account_id)
		VALUES ($1, $2), ($2, $1)`, first, second); err != nil {
		return fmt.Errorf("insert friend pair: %w", err)
	}
	return nil
}

func parseSocialAccountID(w http.ResponseWriter, value string) (pgtype.UUID, bool) {
	var accountID pgtype.UUID
	if value == "" || accountID.Scan(value) != nil || !accountID.Valid {
		http.Error(w, "invalid account_id", http.StatusBadRequest)
		return pgtype.UUID{}, false
	}
	return accountID, true
}

func pathSocialAccountID(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	return parseSocialAccountID(w, r.PathValue("account_id"))
}

func notifySocialEvent(ctx context.Context, webSocket *WebSocketHandler, recipient pgtype.UUID, eventType string, accountID pgtype.UUID) {
	if webSocket == nil {
		return
	}
	if err := webSocket.notifyAccount(ctx, recipient, webSocketResponse{
		Type:      eventType,
		AccountID: accountID.String(),
	}); err != nil {
		slog.ErrorContext(ctx, "notify social event", "event", eventType, "error", err)
	}
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, response any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(response); err != nil {
		slog.ErrorContext(r.Context(), "encode JSON response", "error", err)
	}
}
