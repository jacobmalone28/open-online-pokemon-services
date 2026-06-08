package config

import (
	"testing"
	"time"
)

func TestConfigValidation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     OOPS
		wantErr bool
	}{
		{
			name: "valid config",
			cfg: OOPS{
				App: struct {
					Name    string "env:\"APP_NAME\""
					Version string "env:\"APP_VERSION\""
					Debug   bool   "env:\"APP_DEBUG\""
					Port 	int "env:\"APP_PORT\""
				}{
					Name:    "OOPS",
					Version: "1.0.0",
					Debug:   true,
					Port: 8080,
				},
				Database: DatabaseConfig{
					User:     "testuser",
					Password: "testpass",
					DBName:   "testdb",
					Host:     "localhost",
					Port:     5432,
				},
				Auth: AuthServiceConfig{
					ChallengeCleanupInterval: time.Second,
					ChallengeTTL:             time.Second,
					SessionCleanupInterval:   time.Second,
					SessionTTL:               time.Second,
				},
				Trainer: TrainerServiceConfig{
					Port: 9090,
				},
			},
			wantErr: false,
		},
		{
			name: "missing app name",
			cfg: OOPS{
				App: struct {
					Name    string "env:\"APP_NAME\""
					Version string "env:\"APP_VERSION\""
					Debug   bool   "env:\"APP_DEBUG\""
					Port 	int "env:\"APP_PORT\""
				}{
					Version: "1.0.0",
					Debug:   true,
					Port: 8080,
				},
				Database: DatabaseConfig{
					User:     "testuser",
					Password: "testpass",
					DBName:   "testdb",
					Host:     "localhost",
					Port:     5432,
				},
				Auth: AuthServiceConfig{
					ChallengeCleanupInterval: time.Second,
					ChallengeTTL:             time.Second,
					SessionCleanupInterval:   time.Second,
					SessionTTL:               time.Second,
				},
				Trainer: TrainerServiceConfig{
					Port: 9090,
				},
			},
			wantErr: true,
		},
		{
			name: "invalid database config",
			cfg: OOPS{
				App: struct {
					Name    string "env:\"APP_NAME\""
					Version string "env:\"APP_VERSION\""
					Debug   bool   "env:\"APP_DEBUG\""
					Port 	int "env:\"APP_PORT\""
				}{
					Name:    "OOPS",
					Version: "1.0.0",
					Debug:   true,
					Port: 8080,
				},
				Database: DatabaseConfig{
					User:     "",
					Password: "testpass",
					DBName:   "testdb",
					Host:     "localhost",
					Port:     5432,
				},
				Auth: AuthServiceConfig{
					ChallengeCleanupInterval: time.Second,
					ChallengeTTL:             time.Second,
					SessionCleanupInterval:   time.Second,
					SessionTTL:               time.Second,
				},
				Trainer: TrainerServiceConfig{
					Port: 9090,
				},
			},
			wantErr: true,
		},
		{
			name: "invalid auth config",
			cfg: OOPS{
				App: struct {
					Name    string "env:\"APP_NAME\""
					Version string "env:\"APP_VERSION\""
					Debug   bool   "env:\"APP_DEBUG\""
					Port 	int "env:\"APP_PORT\""
				}{
					Name:    "OOPS",
					Version: "1.0.0",
					Debug:   true,
					Port: 8080,
				},
				Database: DatabaseConfig{
					User:     "testuser",
					Password: "testpass",
					DBName:   "testdb",
					Host:     "localhost",
					Port:     5432,
				},
				Auth: AuthServiceConfig{
					ChallengeCleanupInterval: 0,
					ChallengeTTL:             time.Second,
					SessionCleanupInterval:   time.Second,
					SessionTTL:               time.Second,
				},
				Trainer: TrainerServiceConfig{
					Port: 9090,
				},
			},
			wantErr: true,
		},
		{
			name: "invalid trainer service config",
			cfg: OOPS{
				App: struct {
					Name    string "env:\"APP_NAME\""
					Version string "env:\"APP_VERSION\""
					Debug   bool   "env:\"APP_DEBUG\""
					Port 	int "env:\"APP_PORT\""
				}{
					Name:    "OOPS",
					Version: "1.0.0",
					Debug:   true,
					Port: 8080,
				},
				Database: DatabaseConfig{
					User:     "testuser",
					Password: "testpass",
					DBName:   "testdb",
					Host:     "localhost",
					Port:     5432,
				},
				Auth: AuthServiceConfig{
					ChallengeCleanupInterval: time.Second,
					ChallengeTTL:             time.Second,
					SessionCleanupInterval:   time.Second,
					SessionTTL:               time.Second,
				},
				Trainer: TrainerServiceConfig{
					Port: -1,
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}