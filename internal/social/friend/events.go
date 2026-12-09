package friend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
)

type friendLookup func(context.Context, pgtype.UUID) ([]pgtype.UUID, error)

const (
	EventFriendOnline  = "friend_online"
	EventFriendOffline = "friend_offline"
	EventFriendRequest = "friend_request"
	EventFriendAdded   = "friend_added"
	EventFriendRemoved = "friend_removed"
)

func friendIDs(pool *pgxpool.Pool) friendLookup {
	return func(ctx context.Context, accountID pgtype.UUID) ([]pgtype.UUID, error) {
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
}

// presenceNotifier tells an account's friends when it comes online or goes
// offline.
func presenceNotifier(hub *realtime.Hub, lookup friendLookup) realtime.PresenceListener {
	return func(ctx context.Context, accountID pgtype.UUID, online bool) {
		friendIDs, err := lookup(ctx, accountID)
		if err != nil {
			slog.ErrorContext(ctx, "find friends for presence notification", "error", err)
			return
		}
		eventType := EventFriendOffline
		if online {
			eventType = EventFriendOnline
		}
		message := realtime.Message{Type: eventType, AccountID: accountID.String()}
		for _, friendID := range friendIDs {
			if err := hub.Send(ctx, friendID, message); err != nil {
				slog.ErrorContext(ctx, "notify friend presence", "friend_account_id", friendID.String(), "error", err)
			}
		}
	}
}

func notifyEvent(ctx context.Context, hub *realtime.Hub, recipient pgtype.UUID, eventType string, accountID pgtype.UUID) {
	if err := hub.Send(ctx, recipient, realtime.Message{
		Type:      eventType,
		AccountID: accountID.String(),
	}); err != nil {
		slog.ErrorContext(ctx, "notify social event", "event", eventType, "error", err)
	}
}
