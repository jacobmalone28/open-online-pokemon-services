package middleware

import (
	"context"
	"net/http"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/auth"
)

type contextKey string

const trainerIDContextKey contextKey = "trainerID"

func GetTrainerIDFromContext(ctx context.Context) (int64, bool) {
	trainerID, ok := ctx.Value(trainerIDContextKey).(int64)
	return trainerID, ok
}

func AuthorizationMiddleware(a *auth.AuthService) func(http.Handler) http.HandlerFunc {
	return func(next http.Handler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			token := r.Header.Get("Authorization")
			if token == "" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			trainerID, valid, err := a.GetTrainerIDFromSession(token)
			if err != nil || !valid {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			ctx := context.WithValue(r.Context(), trainerIDContextKey, trainerID)
			next.ServeHTTP(w, r.WithContext(ctx))
		}
	}
}