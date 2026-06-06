package handlers

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/auth"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/trainer"
)

type RegisterRequest struct {
	Username string `json:"username"`
	PublicKey string `json:"public_key"`
	SignedNonce string `json:"signed_nonce"`
}

type RegisterResponse struct {
	Message string `json:"message"`
}


func NewRegisterHandler(a *auth.AuthService, t *trainer.TrainerService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req RegisterRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		if err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		challenge, err := a.GetChallenge(req.PublicKey)
		if err != nil {
			http.Error(w, "Failed to retrieve challenge", http.StatusInternalServerError)
			return
		}

		if !challenge.Verify(req.SignedNonce) {
			http.Error(w, "Invalid signature for nonce", http.StatusBadRequest)
			return
		}

		_, err = t.CreateTrainer(req.Username, req.PublicKey)
		if err != nil {
			http.Error(w, "Failed to create trainer", http.StatusInternalServerError)
			return
		}

		response := RegisterResponse{Message: "Registration successful."}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}
}

func verifyNonce(publicKey string, nonce string, signedNonce string) bool {
	if publicKey == "" || nonce == "" || signedNonce == "" {
		return false
	}

	pubKeyBytes, err := hex.DecodeString(publicKey)
	if err != nil || len(pubKeyBytes) != ed25519.PublicKeySize {
		return false
	}

	sigBytes, err := hex.DecodeString(signedNonce)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pubKeyBytes, []byte(nonce), sigBytes)
}
