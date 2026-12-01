package config

import "testing"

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
				Database: DatabaseConfig{
					Host: "localhost",
					Port: 5432,
					User: "postgres",
					Name: "postgres",
				},
			},
		},
		{
			name: "configured",
			env: map[string]string{
				"OOPS_DEBUG":  "true",
				"DB_URL":      "database.internal",
				"DB_PORT":     "5433",
				"DB_USER":     "oops",
				"DB_PASSWORD": "secret password",
				"DB_NAME":     "oops",
			},
			want: Config{
				DebugMode: true,
				Database: DatabaseConfig{
					Host:     "database.internal",
					Port:     5433,
					User:     "oops",
					Password: "secret password",
					Name:     "oops",
				},
			},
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

func TestDatabaseConnectionString(t *testing.T) {
	cfg := DatabaseConfig{
		Host:     "database.internal",
		Port:     5433,
		User:     "oops",
		Password: "secret password",
		Name:     "oops",
	}

	const want = "postgres://oops:secret%20password@database.internal:5433/oops"
	if got := cfg.ConnectionString(); got != want {
		t.Errorf("ConnectionString() = %q, want %q", got, want)
	}
}

func setConfigEnv(t *testing.T, values map[string]string) {
	t.Helper()

	for _, key := range []string{
		"OOPS_DEBUG",
		"DB_URL",
		"DB_PORT",
		"DB_USER",
		"DB_PASSWORD",
		"DB_NAME",
	} {
		t.Setenv(key, values[key])
	}
}
