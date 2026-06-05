package trainer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"
)

type ChallengeResponse struct {
	Nonce string `json:"challenge"`
}

func NewChallengeHandler(s *TrainerService) http.HandlerFunc {
 	return func(w http.ResponseWriter, r *http.Request) {
  		if r.Method != http.MethodPost {
   			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var nonce, err = generateChallenge(s)
		if err != nil {
			http.Error(w, "Failed to generate challenge", http.StatusInternalServerError)
			return
		}

		// put the nonce in the db
		err = storeNonce(s, nonce)
		if err != nil {
			http.Error(w, "Failed to store nonce", http.StatusInternalServerError)
			return
		}

		response := ChallengeResponse{Nonce: nonce}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
	}
}

func generateChallenge(s *TrainerService) (string, error) {
    raw := make([]byte, 32)
    if _, err := rand.Read(raw); err != nil {
        return "", err
    }
    s.nonce = hex.EncodeToString(raw)
    return s.nonce, nil
}

func storeNonce(s *TrainerService, nonce string) error {
	var ts = time.Now()
	_, err := s.db.Conn.Exec(context.Background(), "INSERT INTO nonces (nonce, created_at) VALUES ($1, $2)", nonce, ts)
	if err != nil {
		return err
	}
	return nil
}