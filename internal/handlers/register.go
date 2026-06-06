package handlers

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/trainer"
)

type RegisterRequest struct {
	Username string `json:"username"`
	PublicKey string `json:"public_key"`
	Nonce string `json:"nonce"`
	SignedNonce string `json:"signed_nonce"`
}

type RegisterResponse struct {
	Message string `json:"message"`
}

type nonceValidator interface {
	ValidateNonce(nonce string) (bool, error)
}

func NewRegisterHandler(a nonceValidator, t *trainer.TrainerService) http.HandlerFunc {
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
		
		if !verifyNonce(req.PublicKey, req.Username, req.Nonce, req.SignedNonce) {
			http.Error(w, "Invalid signature for nonce", http.StatusBadRequest)
			return
		}

		
		exists, err := a.ValidateNonce(req.Nonce)
		if err != nil {
			http.Error(w, "Failed to validate nonce", http.StatusInternalServerError)
			return
		}
		if !exists {
			http.Error(w, "Invalid nonce", http.StatusBadRequest)
			return
		}
		
		

		response := RegisterResponse{Message: "Registration successful."}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}
}

func verifyNonce(publicKeyHex string, username string, nonce string, signedNonceHex string) bool {
	if username == "" || nonce == "" {
		return false
	}

	pubKeyBytes, err := hex.DecodeString(publicKeyHex)
	if err != nil || len(pubKeyBytes) != ed25519.PublicKeySize {
		return false
	}

	sigBytes, err := hex.DecodeString(signedNonceHex)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}

	msg := registrationMessage(username, nonce, pubKeyBytes)
	return ed25519.Verify(pubKeyBytes, msg, sigBytes)
}

func registrationMessage(username string, nonce string, publicKey []byte) []byte {
	return []byte("register:" + username + ":" + nonce + ":" + hex.EncodeToString(publicKey))
}