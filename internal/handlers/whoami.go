package handlers

import (
	"fmt"
	"net/http"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/middleware"
)

func NewWhoAmIHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trainerID, ok := middleware.GetTrainerIDFromContext(r.Context())
		if !ok {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "You are authenticated! trainer_id=%d", trainerID)
	}
}