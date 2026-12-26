package config

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/RobStar11/mc-panel/internal/database"
)

func env(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(nil, env(nil), &bytes.Buffer{})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, ":8080")
	}
	if cfg.Database.Driver != database.DriverSQLite {
		t.Errorf("Database.Driver = %q, want %q", cfg.Database.Driver, database.DriverSQLite)
	}
	if cfg.Database.DSN != "mc-panel.db" {
		t.Errorf("Database.DSN = %q, want %q", cfg.Database.DSN, "mc-panel.db")
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelInfo)
	}
}

func TestLoadFlagsOverrideEnv(t *testing.T) {
	values := map[string]string{
		"MC_PANEL_HTTP_ADDR": ":7000",
		"MC_PANEL_DB_DRIVER": "sqlite",
		"MC_PANEL_DB_DSN":    "old.db",
		"MC_PANEL_LOG_LEVEL": "warn",
	}
	args := []string{
		"--http-addr", "127.0.0.1:9000",
		"--db-driver", "postgres",
		"--db-dsn", "postgres://localhost/mc_panel",
		"--log-level", "debug",
	}
	cfg, err := Load(args, env(values), &bytes.Buffer{})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9000" {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, "127.0.0.1:9000")
	}
	if cfg.Database.Driver != database.DriverPostgres {
		t.Errorf("Database.Driver = %q, want %q", cfg.Database.Driver, database.DriverPostgres)
	}
	if cfg.Database.DSN != "postgres://localhost/mc_panel" {
		t.Errorf("Database.DSN = %q", cfg.Database.DSN)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelDebug)
	}
}

func TestLoadReadsEnv(t *testing.T) {
	values := map[string]string{
		"MC_PANEL_HTTP_ADDR": "127.0.0.1:8081",
		"MC_PANEL_DB_DRIVER": "postgres",
		"MC_PANEL_DB_DSN":    "postgres://localhost/mc_panel",
		"MC_PANEL_LOG_LEVEL": "error",
	}
	cfg, err := Load(nil, env(values), &bytes.Buffer{})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:8081" ||
		cfg.Database.Driver != database.DriverPostgres ||
		cfg.Database.DSN != "postgres://localhost/mc_panel" ||
		cfg.LogLevel != slog.LevelError {
		t.Errorf("Load() = %+v", cfg)
	}
}

func TestLoadRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  map[string]string
	}{
		{name: "invalid driver", args: []string{"--db-driver", "mysql"}},
		{name: "invalid log level", args: []string{"--log-level", "verbose"}},
		{name: "empty http address", args: []string{"--http-addr", ""}},
		{name: "postgres without dsn", args: []string{"--db-driver", "postgres"}},
		{name: "unexpected argument", args: []string{"extra"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Load(tt.args, env(tt.env), &bytes.Buffer{}); err == nil {
				t.Fatal("Load() error = nil, want error")
			}
		})
	}
}
