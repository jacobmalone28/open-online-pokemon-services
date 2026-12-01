package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
)

type Config struct {
	DebugMode bool
	Database  DatabaseConfig
}

type DatabaseConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Name     string
}

func (c DatabaseConfig) ConnectionString() string {
	databaseURL := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.User, c.Password),
		Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:   c.Name,
	}

	return databaseURL.String()
}

func Load() (Config, error) {
	cfg := Config{
		Database: DatabaseConfig{
			Host:     envOrDefault("DB_URL", "localhost"),
			Port:     5432,
			User:     envOrDefault("DB_USER", "postgres"),
			Password: os.Getenv("DB_PASSWORD"),
			Name:     envOrDefault("DB_NAME", "postgres"),
		},
	}

	if value := os.Getenv("OOPS_DEBUG"); value != "" {
		debugMode, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("parse OOPS_DEBUG: %w", err)
		}
		cfg.DebugMode = debugMode
	}

	if value := os.Getenv("DB_PORT"); value != "" {
		port, err := strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			return Config{}, fmt.Errorf("parse DB_PORT %q: must be an integer between 1 and 65535", value)
		}
		cfg.Database.Port = port
	}

	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}
