package handler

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
)

var errInvalidSession = errors.New("invalid or expired session")

func sessionTokenHash(token string) ([sha256.Size]byte, error) {
	tokenBytes, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(tokenBytes) != 32 || base64.RawURLEncoding.EncodeToString(tokenBytes) != token {
		return [sha256.Size]byte{}, errInvalidSession
	}
	return sha256.Sum256([]byte(token)), nil
}

func bearerSessionToken(r *http.Request) (string, error) {
	authorization := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(authorization, prefix) {
		return "", errInvalidSession
	}
	token := strings.TrimPrefix(authorization, prefix)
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
