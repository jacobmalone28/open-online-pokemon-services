package handler

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func ChallengeHandler(pool *pgxpool.Pool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		type challengeRequest struct {
			PublicKey string `json:"public_key"`
		}

		type challengeResponse struct {
			ChallengeID string `json:"challenge_id"`
			ExpiresAt   int64  `json:"expires_at"`
		}

		var request challengeRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			slog.DebugContext(r.Context(), "invalid challenge request", "error", err)
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			slog.DebugContext(r.Context(), "invalid challenge request", "error", "multiple JSON values")
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}

		publicKey, err := base64.StdEncoding.DecodeString(request.PublicKey)
		if err != nil || len(publicKey) != ed25519.PublicKeySize {
			http.Error(w, "public_key must be a base64-encoded 32-byte Ed25519 public key", http.StatusBadRequest)
			return
		}

		expiresAt := time.Now().Add(5 * time.Minute)

		if pool == nil {
			slog.ErrorContext(r.Context(), "persist authentication challenge", "error", "database pool is nil")
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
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
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		response := challengeResponse{
			ChallengeID: challengeID.String(),
			ExpiresAt:   expiresAt.Unix(),
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if err := json.NewEncoder(w).Encode(response); err != nil {
			slog.ErrorContext(r.Context(), "encode challenge response", "error", err)
		}
	})
}
