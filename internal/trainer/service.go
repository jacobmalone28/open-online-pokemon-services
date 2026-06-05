package trainer

import (
	"context"
	"log"
	"time"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/database"
)

type TrainerService struct {
	db    *database.DB
	nonce string
}

func NewTrainerService(cfg config.TrainerServiceConfig, db *database.DB) *TrainerService {
	return &TrainerService{db: db}
}

func (s *TrainerService) StartNonceCleanup(ctx context.Context, interval time.Duration, ttl time.Duration) {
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

func (s *TrainerService) cleanupExpiredNonces(ttl time.Duration) error {
	cutoff := time.Now().Add(-ttl)
	_, err := s.db.Conn.Exec(context.Background(), "DELETE FROM nonces WHERE created_at < $1", cutoff)
	if err != nil {
		return err
	}
	return nil
}

// Creates a new license for the given username and public key, and stores it in the database.
func (s *TrainerService) mintLicense(username string, key string) error {
	_, err := s.db.Conn.Exec(context.Background(), "INSERT INTO licenses (username, public_key) VALUES ($1, $2)", username, key)
	if err != nil {
		return err
	}
	return nil
}

// validateKey checks if the provided public key is valid for the given username.
