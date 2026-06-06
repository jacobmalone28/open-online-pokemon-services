package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/auth"
)

type ChallengeResponse struct {
	Nonce string `json:"challenge"`
}

func NewChallengeHandler(a *auth.AuthService) http.HandlerFunc {
 	return func(w http.ResponseWriter, r *http.Request) {
  		if r.Method != http.MethodPost {
   			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var nonce, err = a.GenerateNonce()
		if err != nil {
			http.Error(w, "Failed to generate challenge", http.StatusInternalServerError)
			return
		}

		response := ChallengeResponse{Nonce: nonce}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}
}

