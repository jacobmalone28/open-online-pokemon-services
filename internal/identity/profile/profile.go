// Package profile manages the public trainer profile attached to an account.
package profile

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/identity/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/platform/httpx"
)

type profileResponse struct {
	ID        string    `json:"id"`
	AccountID string    `json:"account_id"`
	Username  string    `json:"username"`
	Icon      string    `json:"icon"`
	CreatedAt time.Time `json:"created_at"`
}

const maxUsernameLength = 32
const postgresUniqueViolation = "23505"

func Register(s *platform.Services) {
	handler := profileHandler(s.DB)
	s.Routes.Handle("GET /api/v1/profile", handler)
	s.Routes.Handle("GET /api/v1/profile/{account_id}", handler)
	s.Routes.Handle("POST /api/v1/profile", handler)
}

// Require authenticates the request and checks that the account has a
// profile. On failure it writes the 401, 403 or 500 response and returns false.
func Require(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) (pgtype.UUID, bool) {
	accountID, ok := auth.Authenticate(w, r, pool)
	if !ok {
		return pgtype.UUID{}, false
	}
	var hasProfile bool
	if err := pool.QueryRow(r.Context(), `SELECT EXISTS (
		SELECT 1 FROM profile WHERE account_id = $1
	)`, accountID).Scan(&hasProfile); err != nil {
		slog.ErrorContext(r.Context(), "check profile", "error", err)
		httpx.InternalError(w)
		return pgtype.UUID{}, false
	}
	if !hasProfile {
		http.Error(w, "profile required", http.StatusForbidden)
		return pgtype.UUID{}, false
	}
	return accountID, true
}

func profileHandler(pool *pgxpool.Pool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.NoStore(w)

		accountID, ok := auth.Authenticate(w, r, pool)
		if !ok {
			return
		}

		switch r.Method {
		case http.MethodGet:
			if requestedID := r.PathValue("account_id"); requestedID != "" {
				otherID, ok := httpx.ParseAccountID(w, requestedID)
				if !ok {
					return
				}
				readProfile(w, r, pool, otherID)
				return
			}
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
		httpx.InternalError(w)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, profile)
}

func createProfile(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, accountID pgtype.UUID) {
	var request struct {
		Username string `json:"username"`
		Icon     string `json:"icon"`
	}
	if err := httpx.DecodeJSON(w, r, &request); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(request.Username) == "" || utf8.RuneCountInString(request.Username) > maxUsernameLength {
		http.Error(w, fmt.Sprintf("username must contain a non-whitespace character and be at most %d characters", maxUsernameLength), http.StatusBadRequest)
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
		if errors.As(err, &pgErr) && pgErr.Code == postgresUniqueViolation {
			http.Error(w, "profile already exists", http.StatusConflict)
			return
		}
		slog.ErrorContext(r.Context(), "create profile", "error", err)
		httpx.InternalError(w)
		return
	}
	profile.ID = id.String()
	profile.AccountID = accountID.String()
	httpx.WriteJSON(w, r, http.StatusCreated, profile)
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
