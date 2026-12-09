package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/httpx"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/realtime"
)

var errInvalidSession = errors.New("invalid or expired session")

const (
	bearerPrefix      = httpx.BearerScheme + " "
	sessionTokenBytes = 32
)

func sessionTokenHash(token string) ([sha256.Size]byte, error) {
	tokenBytes, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(tokenBytes) != sessionTokenBytes || base64.RawURLEncoding.EncodeToString(tokenBytes) != token {
		return [sha256.Size]byte{}, errInvalidSession
	}
	return sha256.Sum256([]byte(token)), nil
}

func bearerSessionToken(r *http.Request) (string, error) {
	authorization := r.Header.Get(httpx.AuthorizationHeader)
	if !strings.HasPrefix(authorization, bearerPrefix) {
		return "", errInvalidSession
	}
	token := strings.TrimPrefix(authorization, bearerPrefix)
	if token == "" || strings.ContainsAny(token, " \t") {
		return "", errInvalidSession
	}
	return token, nil
}

func authenticateSession(ctx context.Context, pool *pgxpool.Pool, token string) (pgtype.UUID, time.Time, error) {
	tokenHash, err := sessionTokenHash(token)
	if err != nil {
		return pgtype.UUID{}, time.Time{}, err
	}
	if pool == nil {
		return pgtype.UUID{}, time.Time{}, errors.New("database pool is nil")
	}
	var accountID pgtype.UUID
	var expiresAt time.Time
	err = pool.QueryRow(ctx, `SELECT account_id, expires_at FROM session
		WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > clock_timestamp()`,
		tokenHash[:],
	).Scan(&accountID, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, time.Time{}, errInvalidSession
	}
	if err != nil {
		return pgtype.UUID{}, time.Time{}, fmt.Errorf("authenticate session: %w", err)
	}
	return accountID, expiresAt, nil
}

// SessionValidator returns the session lookup used by the WebSocket endpoint.
func SessionValidator(pool *pgxpool.Pool) realtime.SessionValidator {
	return func(ctx context.Context, hash [sha256.Size]byte) (realtime.Session, error) {
		if pool == nil {
			return realtime.Session{}, errors.New("database pool is nil")
		}
		var session realtime.Session
		err := pool.QueryRow(ctx, `SELECT s.account_id, s.expires_at, p.id IS NOT NULL
			FROM session s
			LEFT JOIN profile p ON p.account_id = s.account_id
			WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > clock_timestamp()`,
			hash[:],
		).Scan(&session.AccountID, &session.ExpiresAt, &session.HasProfile)
		if errors.Is(err, pgx.ErrNoRows) {
			return realtime.Session{}, nil
		}
		if err != nil {
			return realtime.Session{}, fmt.Errorf("validate session: %w", err)
		}
		return session, nil
	}
}
