package handler

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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

var errInvalidChallenge = errors.New("invalid or expired authentication challenge")

type completeResponse struct {
	AccountID    string `json:"account_id"`
	AccessToken  string `json:"access_token"`
	ExpiresAt    int64  `json:"expires_at"`
	IsNewAccount bool   `json:"is_new_account"`
	HasProfile   bool   `json:"has_profile"`
}

func CompleteHandler(pool *pgxpool.Pool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")

		var request struct {
			ChallengeID string `json:"challenge_id"`
			Signature   string `json:"signature"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			slog.DebugContext(r.Context(), "invalid completion request", "error", err)
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			slog.DebugContext(r.Context(), "invalid completion request", "error", "multiple JSON values")
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}

		var challengeID pgtype.UUID
		if err := challengeID.Scan(request.ChallengeID); err != nil || !challengeID.Valid {
			http.Error(w, "challenge_id must be a UUID", http.StatusBadRequest)
			return
		}
		signature, err := base64.StdEncoding.DecodeString(request.Signature)
		if err != nil || len(signature) != ed25519.SignatureSize {
			http.Error(w, "signature must be a base64-encoded 64-byte Ed25519 signature", http.StatusBadRequest)
			return
		}

		if pool == nil {
			slog.ErrorContext(r.Context(), "complete authentication", "error", "database pool is nil")
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		response, err := completeAuthentication(r.Context(), pool, challengeID, signature)
		if err == errInvalidChallenge {
			slog.DebugContext(r.Context(), "authentication rejected", "error", err)
			http.Error(w, errInvalidChallenge.Error(), http.StatusUnauthorized)
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "complete authentication", "error", err)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(response); err != nil {
			slog.ErrorContext(r.Context(), "encode completion response", "error", err)
		}
	})
}

func completeAuthentication(ctx context.Context, pool *pgxpool.Pool, challengeID pgtype.UUID, signature []byte) (completeResponse, error) {
	var response completeResponse
	err := db.WithTransaction(ctx, pool, func(tx pgx.Tx) error {
		var publicKey []byte
		err := tx.QueryRow(ctx,
			`DELETE FROM challenge
			 WHERE challenge_id = $1 AND expires_at > clock_timestamp()
			 RETURNING public_key`, challengeID,
		).Scan(&publicKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalidChallenge
		}
		if err != nil {
			return fmt.Errorf("consume challenge: %w", err)
		}
		if len(publicKey) != ed25519.PublicKeySize {
			return errors.New("stored challenge has an invalid public key")
		}
		if !ed25519.Verify(publicKey, []byte(challengeID.String()), signature) {
			return errInvalidChallenge
		}

		var accountID pgtype.UUID
		err = tx.QueryRow(ctx,
			`INSERT INTO account (public_key) VALUES ($1)
			 ON CONFLICT (public_key) DO NOTHING
			 RETURNING id`, publicKey,
		).Scan(&accountID)
		response.IsNewAccount = err == nil
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(ctx, "SELECT id FROM account WHERE public_key = $1", publicKey).Scan(&accountID)
		}
		if err != nil {
			return fmt.Errorf("find or create account: %w", err)
		}
		if err := tx.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM profile WHERE account_id = $1)",
			accountID,
		).Scan(&response.HasProfile); err != nil {
			return fmt.Errorf("check account profile: %w", err)
		}

		tokenBytes := make([]byte, 32)
		if _, err := rand.Read(tokenBytes); err != nil {
			return fmt.Errorf("generate session token: %w", err)
		}
		token := base64.RawURLEncoding.EncodeToString(tokenBytes)
		tokenHash := sha256.Sum256([]byte(token))
		expiresAt := time.Now().Add(time.Hour).Truncate(time.Second)
		if _, err := tx.Exec(ctx,
			`INSERT INTO session (account_id, token_hash, expires_at) VALUES ($1, $2, $3)`,
			accountID, tokenHash[:], expiresAt,
		); err != nil {
			return fmt.Errorf("create session: %w", err)
		}

		response.AccountID = accountID.String()
		response.AccessToken = token
		response.ExpiresAt = expiresAt.Unix()
		return nil
	})
	if err != nil {
		return completeResponse{}, err
	}
	return response, nil
}
