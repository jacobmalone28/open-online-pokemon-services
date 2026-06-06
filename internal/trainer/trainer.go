package trainer

import (
	"context"
	"strconv"
	"strings"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/database"
)

type TrainerService struct {
	db    *database.DB
}

type Trainer struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	PublicKey string `json:"public_key"`
}

func normalizePublicKey(pk string) string {
	return strings.ToLower(strings.TrimSpace(pk))
}

// Creates and Returns a new TrainerService with the given configuration and database connection.
func NewTrainerService(cfg config.TrainerServiceConfig, db *database.DB) *TrainerService {
	return &TrainerService{db: db}
}

// Creates a new trainer for the given username and public key, and stores it in the database.
// Returns the ID of the newly created trainer or an error if the operation fails.
func (s *TrainerService) CreateTrainer(username string, key string) (string, error) {
	key = normalizePublicKey(key)
	var trainerID int64
	err := s.db.Conn.QueryRow(context.Background(), "INSERT INTO trainer (username, public_key) VALUES ($1, $2) RETURNING id", username, key).Scan(&trainerID)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(trainerID, 10), nil
}

// Gets the trainer ID by public key.
func (s *TrainerService) GetTrainerIDByPublicKey(publicKey string) (int64, error) {
	publicKey = normalizePublicKey(publicKey)
	var trainerID int64
	err := s.db.Conn.QueryRow(context.Background(), "SELECT id FROM trainer WHERE public_key = $1", publicKey).Scan(&trainerID)
	if err != nil {
		return 0, err
	}
	return trainerID, nil
}
