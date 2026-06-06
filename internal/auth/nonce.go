package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"time"
)

func (s *AuthService) GenerateNonce() (string, error) {
	var ts = time.Now()

	// generate a random nonce
    raw := make([]byte, 32)
    if _, err := rand.Read(raw); err != nil {
        return "", err
    }
    nonce := hex.EncodeToString(raw)
    _, err := s.db.Conn.Exec(context.Background(), "INSERT INTO nonce (nonce, created_at) VALUES ($1, $2)", nonce, ts)
    if err != nil {
        return "", err
    }
    return nonce, nil
}

// ValidateNonce checks if the provided nonce exists and atomically deletes it to prevent replay.
func (a *AuthService) ValidateNonce(nonce string) (bool, error) {
	res, err := a.db.Conn.Exec(context.Background(), "DELETE FROM nonce WHERE nonce = $1", nonce)
	if err != nil {
		return false, err
	}
	return res.RowsAffected() == 1, nil
}

func (a *AuthService) nonceExists(nonce string) (bool, error) {
	var exists bool
	err := a.db.Conn.QueryRow(context.Background(), "SELECT EXISTS(SELECT 1 FROM nonce WHERE nonce = $1)", nonce).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists, nil

}

// DeleteNonce removes a nonce from the database, typically after it has been successfully validated and used in the registration process. This prevents reuse of the same nonce for multiple registration attempts.
func (s *AuthService) DeleteNonce(nonce string) error {
	_, err := s.db.Conn.Exec(context.Background(), "DELETE FROM nonce WHERE nonce = $1", nonce)
	if err != nil {
		return err
	}
	return nil
}

func (s *AuthService) startNonceCleanup(ctx context.Context, interval time.Duration, ttl time.Duration) {
	ticker := time.NewTicker(interval)

	go func() {
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.cleanupExpiredNonces(ttl); err != nil {
					log.Printf("nonce cleanup failed: %v", err)
				}
			}
		}
	}()
}

func (s *AuthService) cleanupExpiredNonces(ttl time.Duration) error {
	cutoff := time.Now().Add(-ttl)
	_, err := s.db.Conn.Exec(context.Background(), "DELETE FROM nonce WHERE created_at < $1", cutoff)
	if err != nil {
		return err
	}
	return nil
}