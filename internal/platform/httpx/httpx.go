// Package httpx contains the HTTP conventions shared by feature handlers.
package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
)

const maxBodyBytes = 1024

const (
	AuthorizationHeader = "Authorization"
	BearerScheme        = "Bearer"
	CacheControlHeader  = "Cache-Control"
	PragmaHeader        = "Pragma"
	ContentTypeHeader   = "Content-Type"
	JSONContentType     = "application/json"
)

// NoStore marks a response as personal so that it is never cached.
func NoStore(w http.ResponseWriter) {
	w.Header().Set(CacheControlHeader, "no-store")
	w.Header().Set(PragmaHeader, "no-cache")
}

// DecodeJSON reads a single JSON value of at most 1 KiB into dst and rejects
// unknown fields and trailing data. The caller writes the 400 response.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("multiple JSON values")
	}
	return nil
}

func WriteJSON(w http.ResponseWriter, r *http.Request, status int, response any) {
	w.Header().Set(ContentTypeHeader, JSONContentType)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(response); err != nil {
		slog.ErrorContext(r.Context(), "encode JSON response", "error", err)
	}
}

func Unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", BearerScheme)
	http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
}

func InternalError(w http.ResponseWriter) {
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// ParseAccountID parses an account UUID, writing a 400 response when invalid.
func ParseAccountID(w http.ResponseWriter, value string) (pgtype.UUID, bool) {
	var accountID pgtype.UUID
	if value == "" || accountID.Scan(value) != nil || !accountID.Valid {
		http.Error(w, "invalid account_id", http.StatusBadRequest)
		return pgtype.UUID{}, false
	}
	return accountID, true
}

// PathAccountID parses the {account_id} path value.
func PathAccountID(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	return ParseAccountID(w, r.PathValue("account_id"))
}
