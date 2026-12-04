package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type profileResponse struct {
	ID        string    `json:"id"`
	AccountID string    `json:"account_id"`
	Username  string    `json:"username"`
	Icon      string    `json:"icon"`
	CreatedAt time.Time `json:"created_at"`
}

func ProfileHandler(pool *pgxpool.Pool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")

		token, err := bearerSessionToken(r)
		if err != nil {
			unauthorized(w)
			return
		}
		accountID, _, err := authenticateSession(r.Context(), pool, token)
		if err == errInvalidSession {
			unauthorized(w)
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "authenticate profile request", "error", err)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		switch r.Method {
		case http.MethodGet:
			readProfile(w, r, pool, accountID)
		case http.MethodPost:
			createProfile(w, r, pool, accountID)
		default:
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		}
	})
}

func readProfile(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, accountID pgtype.UUID) {
	profile, err := findProfile(r, pool, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "profile required", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "read profile", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writeProfile(w, r, http.StatusOK, profile)
}

func createProfile(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, accountID pgtype.UUID) {
	var request struct {
		Username string `json:"username"`
		Icon     string `json:"icon"`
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
	if strings.TrimSpace(request.Username) == "" || utf8.RuneCountInString(request.Username) > 32 {
		http.Error(w, "username must contain a non-whitespace character and be at most 32 characters", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(request.Icon) == "" {
		http.Error(w, "icon must contain a non-whitespace character", http.StatusBadRequest)
		return
	}

	var profile profileResponse
	var id pgtype.UUID
	err := pool.QueryRow(r.Context(), `INSERT INTO profile (account_id, username, icon)
		VALUES ($1, $2, $3)
		RETURNING id, username, icon, created_at`, accountID, request.Username, request.Icon,
	).Scan(&id, &profile.Username, &profile.Icon, &profile.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			http.Error(w, "profile already exists", http.StatusConflict)
			return
		}
		slog.ErrorContext(r.Context(), "create profile", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	profile.ID = id.String()
	profile.AccountID = accountID.String()
	writeProfile(w, r, http.StatusCreated, profile)
}

func findProfile(r *http.Request, pool *pgxpool.Pool, accountID pgtype.UUID) (profileResponse, error) {
	var profile profileResponse
	var id pgtype.UUID
	err := pool.QueryRow(r.Context(),
		`SELECT id, username, icon, created_at FROM profile WHERE account_id = $1`,
		accountID,
	).Scan(&id, &profile.Username, &profile.Icon, &profile.CreatedAt)
	profile.ID = id.String()
	profile.AccountID = accountID.String()
	return profile, err
}

func writeProfile(w http.ResponseWriter, r *http.Request, status int, profile profileResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(profile); err != nil {
		slog.ErrorContext(r.Context(), "encode profile response", "error", err)
	}
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
}
