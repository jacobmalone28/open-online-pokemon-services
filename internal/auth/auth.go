package auth

import (
	"context"
	"time"

	"github.com/jacobmalone28/open-online-pokemon-services/internal/config"
	"github.com/jacobmalone28/open-online-pokemon-services/internal/database"
)

type AuthService struct {
	db *database.DB

	sessionTTL time.Duration
}

func NewAuthService(cfg config.AuthServiceConfig, db *database.DB) *AuthService {
	s := &AuthService{db: db, sessionTTL: cfg.SessionTTL}
	s.startChallengeCleanup(context.Background(), cfg.ChallengeCleanupInterval, cfg.ChallengeTTL)
	return s
}





