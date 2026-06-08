package handlers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/trainer"
)

type LoginRequest struct {
	PublicKey string `json:"public_key"`
	SignedNonce string `json:"signed_nonce"`
}

type LoginResponse struct {
	Message string `json:"message"`
	Token string `json:"token"`
}

func NewLoginHandler(a *auth.AuthService, t *trainer.TrainerService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req LoginRequest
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

		// find the challenge associated with the public key and verify the signature
		challenge, err := a.GetChallenge(req.PublicKey)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, "No active challenge for public key", http.StatusBadRequest)
				return
			}
			http.Error(w, "Failed to retrieve challenge", http.StatusInternalServerError)
			return
		}

		if !challenge.Verify(req.SignedNonce) {
			http.Error(w, "Invalid signature for nonce", http.StatusBadRequest)
			return
		}

		// get the trainer ID by public key
		trainerID, err := t.GetTrainerIDByPublicKey(req.PublicKey)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				http.Error(w, "Trainer not found", http.StatusBadRequest)
				return
			}
			http.Error(w, "Failed to retrieve trainer", http.StatusInternalServerError)
			return
		}

		// create a session for the trainer
		token, err := a.CreateSession(trainerID)
		if err != nil {
			log.Printf("Failed to create session for trainer_id=%d public_key=%s: %v", trainerID, req.PublicKey, err)
			http.Error(w, "Failed to create session", http.StatusInternalServerError)
			return
		}

		err = a.DeleteChallenge(req.PublicKey)
		if err != nil {
			log.Printf("Failed to delete challenge for public key %s: %v", req.PublicKey, err)
		}

		response := LoginResponse{Message: "Login successful.", Token: token}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)	
	}
}