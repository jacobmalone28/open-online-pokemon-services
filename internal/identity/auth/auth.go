// Package auth implements the challenge-response sign-in flow and the session
// tokens that every other feature authenticates with.
package auth

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/cleanup"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/httpx"
)

const (
	ChallengeLifetime = 5 * time.Minute
	SessionLifetime   = time.Hour
)

var cleanupJobs = []cleanup.Job{
	{Name: challengeCleanupName, Query: cleanupChallengeQuery},
	{Name: sessionCleanupName, Query: cleanupSessionQuery},
}

const (
	challengeCleanupName  = "challenge"
	sessionCleanupName    = "session"
	cleanupChallengeQuery = "DELETE FROM challenge WHERE expires_at <= clock_timestamp()"
	cleanupSessionQuery   = "DELETE FROM session WHERE expires_at <= clock_timestamp()"
)

func Register(s *platform.Services) {
	s.Routes.Handle("POST /api/v1/auth/challenge", challengeHandler(s.DB))
	s.Routes.Handle("POST /api/v1/auth/complete", completeHandler(s.DB))
	s.Cleanup = append(s.Cleanup, cleanupJobs...)
}

// Authenticate resolves the request's bearer session token to an account. On
// failure it writes the 401 or 500 response and returns false.
func Authenticate(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) (pgtype.UUID, bool) {
	token, err := bearerSessionToken(r)
	if err != nil {
		httpx.Unauthorized(w)
		return pgtype.UUID{}, false
	}
	accountID, _, err := authenticateSession(r.Context(), pool, token)
	if errors.Is(err, errInvalidSession) {
		httpx.Unauthorized(w)
		return pgtype.UUID{}, false
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "authenticate request", "error", err)
		httpx.InternalError(w)
		return pgtype.UUID{}, false
	}
	return accountID, true
}
