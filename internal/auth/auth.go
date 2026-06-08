package auth

import (
	"context"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/database"
)

type AuthService struct {
	db *database.DB
}

func NewAuthService(cfg config.AuthServiceConfig, db *database.DB) *AuthService {
	s := &AuthService{db: db}
	s.startChallengeCleanup(context.Background(), cfg.ChallengeCleanupInterval, cfg.ChallengeTTL)
	s.startSessionCleanup(context.Background(), cfg.SessionCleanupInterval, cfg.SessionTTL)
	return s
}





