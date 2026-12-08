package auth

import (
	"crypto/ed25519"
	"encoding/base64"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/httpx"
)

func challengeHandler(pool *pgxpool.Pool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		type challengeRequest struct {
			PublicKey string `json:"public_key"`
		}

		type challengeResponse struct {
			ChallengeID string `json:"challenge_id"`
			ExpiresAt   int64  `json:"expires_at"`
		}

		var request challengeRequest
		if err := httpx.DecodeJSON(w, r, &request); err != nil {
			slog.DebugContext(r.Context(), "invalid challenge request", "error", err)
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}

		publicKey, err := base64.StdEncoding.DecodeString(request.PublicKey)
		if err != nil || len(publicKey) != ed25519.PublicKeySize {
			http.Error(w, "public_key must be a base64-encoded 32-byte Ed25519 public key", http.StatusBadRequest)
			return
		}

		expiresAt := time.Now().Add(ChallengeLifetime)

		if pool == nil {
			slog.ErrorContext(r.Context(), "persist authentication challenge", "error", "database pool is nil")
			httpx.InternalError(w)
			return
		}

		var challengeID pgtype.UUID
		err = pool.QueryRow(
			r.Context(),
			`INSERT INTO challenge (public_key, expires_at)
			 VALUES ($1, $2)
			 RETURNING challenge_id`,
			publicKey,
			expiresAt,
		).Scan(&challengeID)
		if err != nil {
			slog.ErrorContext(r.Context(), "persist authentication challenge", "error", err)
			httpx.InternalError(w)
			return
		}

		response := challengeResponse{
			ChallengeID: challengeID.String(),
			ExpiresAt:   expiresAt.Unix(),
		}

		httpx.WriteJSON(w, r, http.StatusOK, response)
	})
}
