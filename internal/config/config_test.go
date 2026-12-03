package config

import (
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{
			name: "defaults",
			want: Config{
				CleanupInterval: 5 * time.Minute,
				HTTP: HTTPConfig{
					Port: 8080,
				},
				Database: DatabaseConfig{
					Host:    "localhost",
					Port:    5432,
					User:    "postgres",
					Name:    "postgres",
					SSLMode: "prefer",
				},
			},
		},
		{
			name: "configured",
			env: map[string]string{
				"OOPS_DEBUG":            "true",
				"OOPS_HOST":             "127.0.0.1",
				"OOPS_PORT":             "9090",
				"OOPS_CLEANUP_INTERVAL_MINUTES": "90",
				"DB_URL":                "database.internal",
				"DB_PORT":               "5433",
				"DB_USER":               "oops",
				"DB_PASSWORD":           "secret password",
				"DB_NAME":               "oops",
				"DB_SSL_MODE":           "require",
			},
			want: Config{
				DebugMode:       true,
				CleanupInterval: 90 * time.Minute,
				HTTP: HTTPConfig{
					Host: "127.0.0.1",
					Port: 9090,
				},
				Database: DatabaseConfig{
					Host:     "database.internal",
					Port:     5433,
					User:     "oops",
					Password: "secret password",
					Name:     "oops",
					SSLMode:  "require",
				},
			},
		},
		{
			name:    "invalid cleanup interval",
			env:     map[string]string{"OOPS_CLEANUP_INTERVAL_MINUTES": "five minutes"},
			wantErr: true,
		},
		{
			name:    "zero cleanup interval",
			env:     map[string]string{"OOPS_CLEANUP_INTERVAL_MINUTES": "0"},
			wantErr: true,
		},
		{
			name:    "negative cleanup interval",
			env:     map[string]string{"OOPS_CLEANUP_INTERVAL_MINUTES": "-1"},
			wantErr: true,
		},
		{
			name:    "cleanup interval with units",
			env:     map[string]string{"OOPS_CLEANUP_INTERVAL_MINUTES": "5m"},
			wantErr: true,
		},
		{
			name:    "fractional cleanup interval",
			env:     map[string]string{"OOPS_CLEANUP_INTERVAL_MINUTES": "1.5"},
			wantErr: true,
		},
		{
			name:    "cleanup interval overflows duration",
			env:     map[string]string{"OOPS_CLEANUP_INTERVAL_MINUTES": "153722868"},
			wantErr: true,
		},
		{
			name:    "non-numeric HTTP port",
			env:     map[string]string{"OOPS_PORT": "not-a-port"},
			wantErr: true,
		},
		{
			name:    "HTTP port below range",
			env:     map[string]string{"OOPS_PORT": "0"},
			wantErr: true,
		},
		{
			name:    "HTTP port above range",
			env:     map[string]string{"OOPS_PORT": "65536"},
			wantErr: true,
		},
		{
			name:    "invalid debug mode",
			env:     map[string]string{"OOPS_DEBUG": "not-a-boolean"},
			wantErr: true,
		},
		{
			name:    "non-numeric database port",
			env:     map[string]string{"DB_PORT": "not-a-port"},
			wantErr: true,
		},
		{
			name:    "database port below range",
			env:     map[string]string{"DB_PORT": "0"},
			wantErr: true,
		},
		{
			name:    "database port above range",
			env:     map[string]string{"DB_PORT": "65536"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setConfigEnv(t, tt.env)

			got, err := Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("Load() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadMaximumCleanupInterval(t *testing.T) {
	setConfigEnv(t, map[string]string{"OOPS_CLEANUP_INTERVAL_MINUTES": "153722867"})
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Duration(153722867) * time.Minute; got.CleanupInterval != want {
		t.Errorf("cleanup interval = %s, want %s", got.CleanupInterval, want)
	}
}

func TestDatabaseConnectionString(t *testing.T) {
	cfg := DatabaseConfig{
		Host:     "database.internal",
		Port:     5433,
		User:     "oops",
		Password: "secret password",
		Name:     "oops",
		SSLMode:  "require",
	}

	const want = "postgres://oops:secret%20password@database.internal:5433/oops?sslmode=require"
	if got := cfg.ConnectionString(); got != want {
		t.Errorf("ConnectionString() = %q, want %q", got, want)
	}
}

func setConfigEnv(t *testing.T, values map[string]string) {
	t.Helper()

	for _, key := range []string{
		"OOPS_DEBUG",
		"OOPS_HOST",
		"OOPS_PORT",
		"OOPS_CLEANUP_INTERVAL_MINUTES",
		"DB_URL",
		"DB_PORT",
		"DB_USER",
		"DB_PASSWORD",
		"DB_NAME",
		"DB_SSL_MODE",
	} {
		t.Setenv(key, values[key])
	}
}
