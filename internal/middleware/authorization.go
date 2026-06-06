package middleware

import (
	"net/http"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/auth"
)

func AuthorizationMiddleware(a *auth.AuthService) func(http.Handler) http.HandlerFunc {
	return func(next http.Handler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			token := r.Header.Get("Authorization")
			if token == "" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			valid, err := a.ValidateSession(token)
			if err != nil || !valid {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		}
	}
}