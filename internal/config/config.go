package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

type OOPS struct {
	App struct {
		Name    string `env:"APP_NAME"`
		Version string `env:"APP_VERSION"`
		Debug   bool   `env:"APP_DEBUG"`
		Port 	int `env:"APP_PORT"`
	}

	Database DatabaseConfig

	Auth AuthServiceConfig
	Trainer TrainerServiceConfig
}

func (cfg OOPS) Validate() error {
	if cfg.App.Name == "" {
		return fmt.Errorf("app name is required")
	}
	if cfg.App.Version == "" {
		return fmt.Errorf("app version is required")
	}
	if cfg.App.Port <= 0 {
		return fmt.Errorf("app port must be a positive integer")
	}
	if cfg.Database.User == "" {
		return fmt.Errorf("database user is required")
	}
	err := cfg.Database.Validate()
	if err != nil {
		return fmt.Errorf("invalid database config: %w", err)
	}

	err = cfg.Auth.Validate()
	if err != nil {
		return fmt.Errorf("invalid auth service config: %w", err)
	}

	err = cfg.Trainer.Validate()
	if err != nil {
		return fmt.Errorf("invalid trainer service config: %w", err)
	}

	return nil
}
type DatabaseConfig struct {
	User     string `env:"DB_USER"`
	Password string `env:"DB_PASSWORD"`
	DBName   string `env:"DB_NAME"`
	Host     string `env:"DB_HOST"`
	Port     int    `env:"DB_PORT"`
}

func (cfg DatabaseConfig) Validate() error {
	if cfg.User == "" {
		return fmt.Errorf("database user is required")
	}
	if cfg.Password == "" {
		return fmt.Errorf("database password is required")
	}
	if cfg.DBName == "" {
		return fmt.Errorf("database name is required")
	}
	if cfg.Host == "" {
		return fmt.Errorf("database host is required")
	}
	if cfg.Port <= 0 {
		return fmt.Errorf("database port must be a positive integer")
	}
	return nil
}

type AuthServiceConfig struct {
	ChallengeCleanupInterval time.Duration `env:"AUTH_CHALLENGE_CLEANUP_INTERVAL"`
	ChallengeTTL             time.Duration `env:"AUTH_CHALLENGE_TTL"`
	SessionCleanupInterval   time.Duration `env:"AUTH_SESSION_CLEANUP_INTERVAL"`
	SessionTTL               time.Duration `env:"AUTH_SESSION_TTL"`
}

func (cfg AuthServiceConfig) Validate() error {
	if cfg.ChallengeCleanupInterval <= 0 {
		return fmt.Errorf("auth challenge cleanup interval must be a positive duration")
	}
	if cfg.ChallengeTTL <= 0 {
		return fmt.Errorf("auth challenge TTL must be a positive duration")
	}
	if cfg.SessionCleanupInterval <= 0 {
		return fmt.Errorf("auth session cleanup interval must be a positive duration")
	}
	if cfg.SessionTTL <= 0 {
		return fmt.Errorf("auth session TTL must be a positive duration")	
	}
	return nil
}

type TrainerServiceConfig struct {
	Port int `env:"TRAINER_PORT"`
}

func (cfg TrainerServiceConfig) Validate() error {
	if cfg.Port <= 0 {
		return fmt.Errorf("trainer service port must be a positive integer")
	}
	return nil
}

func LoadConfig() OOPS {
	var cfg OOPS
	err := env.Parse(&cfg)
	if err != nil {
		panic(err)
	}
	return cfg
}