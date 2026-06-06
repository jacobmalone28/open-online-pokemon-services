package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/auth"
)

type ChallengeRequest struct {
	PublicKey string `json:"public_key"`
}

type ChallengeResponse struct {
	Nonce string `json:"challenge"`
}

func NewChallengeHandler(a *auth.AuthService) http.HandlerFunc {
 	return func(w http.ResponseWriter, r *http.Request) {
  		if r.Method != http.MethodPost {
   			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req ChallengeRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		if err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		req.PublicKey = strings.ToLower(strings.TrimSpace(req.PublicKey))
		if req.PublicKey == "" {
			http.Error(w, "public_key is required", http.StatusBadRequest)
			return
		}
		challenge, err := a.CreateChallenge(req.PublicKey)
		if err != nil {
			http.Error(w, "Failed to generate challenge", http.StatusInternalServerError)
			return
		}

		response := ChallengeResponse{Nonce: challenge.Nonce}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}
}

