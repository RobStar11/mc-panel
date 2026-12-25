package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/RobStar11/mc-panel/migrations"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

type Driver string

const (
	DriverSQLite   Driver = "sqlite"
	DriverPostgres Driver = "postgres"
)

type Config struct {
	Driver Driver
	DSN    string
}

func ParseDriver(value string) (Driver, error) {
	switch Driver(strings.ToLower(strings.TrimSpace(value))) {
	case DriverSQLite:
		return DriverSQLite, nil
	case DriverPostgres:
		return DriverPostgres, nil
	default:
		return "", fmt.Errorf("unsupported database driver %q: use sqlite or postgres", value)
	}
}

func Open(ctx context.Context, cfg Config) (*sqlx.DB, error) {
	driverName, dsn, err := resolveDriver(cfg)
	if err != nil {
		return nil, err
	}

	db, err := sqlx.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", cfg.Driver, err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to %s database: %w", cfg.Driver, err)
	}

	return db, nil
}

func Migrate(ctx context.Context, db *sqlx.DB, driver Driver, logger *slog.Logger) (int, error) {
	dialect, fsys, err := migrationSource(driver)
	if err != nil {
		return 0, err
	}
	if logger == nil {
		logger = slog.Default()
	}

	provider, err := goose.NewProvider(dialect, db.DB, fsys, goose.WithSlog(logger))
	if err != nil {
		return 0, fmt.Errorf("create migration provider: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return 0, fmt.Errorf("apply %s migrations: %w", driver, err)
	}
	return len(results), nil
}

func resolveDriver(cfg Config) (string, string, error) {
	switch cfg.Driver {
	case DriverSQLite:
		if strings.TrimSpace(cfg.DSN) == "" {
			return "", "", errors.New("sqlite DSN must not be empty")
		}
		return "sqlite", sqliteDSN(cfg.DSN), nil
	case DriverPostgres:
		if strings.TrimSpace(cfg.DSN) == "" {
			return "", "", errors.New("postgres DSN must not be empty")
		}
		return "pgx", cfg.DSN, nil
	default:
		return "", "", fmt.Errorf("unsupported database driver %q", cfg.Driver)
	}
}

func sqliteDSN(dsn string) string {
	if strings.HasPrefix(dsn, "file:") {
		return dsn
	}
	const pragmas = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	if dsn == ":memory:" {
		return "file::memory:?" + pragmas
	}
	return "file:" + dsn + "?" + pragmas
}

func migrationSource(driver Driver) (goose.Dialect, fs.FS, error) {
	switch driver {
	case DriverSQLite:
		return goose.DialectSQLite3, migrations.SQLite(), nil
	case DriverPostgres:
		return goose.DialectPostgres, migrations.Postgres(), nil
	default:
		return "", nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}
