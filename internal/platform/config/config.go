package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"
)

type Config struct {
	DebugMode       bool
	CleanupInterval time.Duration
	HTTP            HTTPConfig
	Database        DatabaseConfig
}

type HTTPConfig struct {
	Host string
	Port int
}

type DatabaseConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	Name     string
	SSLMode  string
}

func (c DatabaseConfig) ConnectionString() string {
	databaseURL := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.User, c.Password),
		Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:   c.Name,
	}
	query := databaseURL.Query()
	query.Set("sslmode", c.SSLMode)
	databaseURL.RawQuery = query.Encode()

	return databaseURL.String()
}

func Load() (Config, error) {
	cfg := Config{
		CleanupInterval: 5 * time.Minute,
		HTTP: HTTPConfig{
			Host: os.Getenv("OOPS_HOST"),
			Port: 8080,
		},
		Database: DatabaseConfig{
			Host:     envOrDefault("DB_URL", "localhost"),
			Port:     5432,
			User:     envOrDefault("DB_USER", "postgres"),
			Password: os.Getenv("DB_PASSWORD"),
			Name:     envOrDefault("DB_NAME", "postgres"),
			SSLMode:  envOrDefault("DB_SSL_MODE", "prefer"),
		},
	}

	if value := os.Getenv("OOPS_CLEANUP_INTERVAL_MINUTES"); value != "" {
		const maxMinutes = int64((1<<63 - 1) / time.Minute)
		minutes, err := strconv.ParseInt(value, 10, 64)
		if err != nil || minutes <= 0 || minutes > maxMinutes {
			return Config{}, fmt.Errorf("parse OOPS_CLEANUP_INTERVAL_MINUTES %q: must be a positive whole number of minutes up to %d", value, maxMinutes)
		}
		cfg.CleanupInterval = time.Duration(minutes) * time.Minute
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

	if value := os.Getenv("OOPS_PORT"); value != "" {
		port, err := strconv.Atoi(value)
		if err != nil || port < 1 || port > 65535 {
			return Config{}, fmt.Errorf("parse OOPS_PORT %q: must be an integer between 1 and 65535", value)
		}
		cfg.HTTP.Port = port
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
