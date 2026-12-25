package database

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenSQLiteAndMigrate(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "panel.db")

	db, err := Open(ctx, Config{Driver: DriverSQLite, DSN: dsn})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	var journalMode string
	if err := db.GetContext(ctx, &journalMode, "PRAGMA journal_mode"); err != nil {
		t.Fatalf("read journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var foreignKeys int
	if err := db.GetContext(ctx, &foreignKeys, "PRAGMA foreign_keys"); err != nil {
		t.Fatalf("read foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}

	var busyTimeout int
	if err := db.GetContext(ctx, &busyTimeout, "PRAGMA busy_timeout"); err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busyTimeout)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	applied, err := Migrate(ctx, db, DriverSQLite, logger)
	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if applied != 1 {
		t.Errorf("first Migrate() applied = %d, want 1", applied)
	}
	applied, err = Migrate(ctx, db, DriverSQLite, logger)
	if err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
	if applied != 0 {
		t.Errorf("second Migrate() applied = %d, want 0", applied)
	}
}

func TestParseDriver(t *testing.T) {
	tests := []struct {
		input string
		want  Driver
		ok    bool
	}{
		{input: "sqlite", want: DriverSQLite, ok: true},
		{input: " Postgres ", want: DriverPostgres, ok: true},
		{input: "mysql", ok: false},
	}
	for _, tt := range tests {
		got, err := ParseDriver(tt.input)
		if tt.ok && (err != nil || got != tt.want) {
			t.Errorf("ParseDriver(%q) = %q, %v; want %q", tt.input, got, err, tt.want)
		}
		if !tt.ok && err == nil {
			t.Errorf("ParseDriver(%q) error = nil, want error", tt.input)
		}
	}
}

func TestResolveDriver(t *testing.T) {
	driverName, dsn, err := resolveDriver(Config{Driver: DriverPostgres, DSN: "postgres://localhost/mc_panel"})
	if err != nil {
		t.Fatalf("resolveDriver() error = %v", err)
	}
	if driverName != "pgx" || dsn != "postgres://localhost/mc_panel" {
		t.Errorf("resolveDriver() = %q, %q", driverName, dsn)
	}

	driverName, dsn, err = resolveDriver(Config{Driver: DriverSQLite, DSN: "/data/panel.db"})
	if err != nil {
		t.Fatalf("resolveDriver() error = %v", err)
	}
	if driverName != "sqlite" {
		t.Errorf("driverName = %q, want sqlite", driverName)
	}
	if !strings.HasPrefix(dsn, "file:/data/panel.db?") ||
		!strings.Contains(dsn, "_pragma=journal_mode(WAL)") {
		t.Errorf("sqlite dsn = %q", dsn)
	}
}

func TestSQLiteDSNPreservesFileURI(t *testing.T) {
	const custom = "file:custom.db?_pragma=busy_timeout(1000)"
	if got := sqliteDSN(custom); got != custom {
		t.Errorf("sqliteDSN(%q) = %q, want unchanged", custom, got)
	}
}

func TestMigrationSources(t *testing.T) {
	dialect, fsys, err := migrationSource(DriverSQLite)
	if err != nil || dialect == "" || fsys == nil {
		t.Errorf("sqlite migrationSource() = %v, %v, %v", dialect, fsys, err)
	}
	dialect, fsys, err = migrationSource(DriverPostgres)
	if err != nil || dialect == "" || fsys == nil {
		t.Errorf("postgres migrationSource() = %v, %v, %v", dialect, fsys, err)
	}
	if _, _, err := migrationSource(Driver("unknown")); err == nil {
		t.Error("unknown migrationSource() error = nil, want error")
	}
}
