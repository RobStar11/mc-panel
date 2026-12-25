package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/RobStar11/mc-panel/internal/database"
)

const (
	envHTTPAddr = "MC_PANEL_HTTP_ADDR"
	envDBDriver = "MC_PANEL_DB_DRIVER"
	envDBDSN    = "MC_PANEL_DB_DSN"
	envLogLevel = "MC_PANEL_LOG_LEVEL"
)

type Config struct {
	HTTPAddr string
	Database database.Config
	LogLevel slog.Level
}

func Load(args []string, getenv func(string) string, output io.Writer) (Config, error) {
	if getenv == nil {
		return Config{}, errors.New("getenv must not be nil")
	}
	if output == nil {
		output = io.Discard
	}

	flags := flag.NewFlagSet("mc-panel", flag.ContinueOnError)
	flags.SetOutput(output)

	httpAddr := envOr(getenv, envHTTPAddr, ":8080")
	dbDriverText := envOr(getenv, envDBDriver, string(database.DriverSQLite))
	dbDSN := getenv(envDBDSN)
	logLevelText := envOr(getenv, envLogLevel, "info")

	flags.StringVar(&httpAddr, "http-addr", httpAddr, "HTTP listen address")
	flags.StringVar(&dbDriverText, "db-driver", dbDriverText, "database driver: sqlite or postgres")
	flags.StringVar(&dbDSN, "db-dsn", dbDSN, "database DSN (defaults to mc-panel.db for sqlite; required for postgres)")
	flags.StringVar(&logLevelText, "log-level", logLevelText, "log level: debug, info, warn, or error")

	if err := flags.Parse(args); err != nil {
		return Config{}, err
	}
	if flags.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}

	httpAddr = strings.TrimSpace(httpAddr)
	if httpAddr == "" {
		return Config{}, errors.New("http-addr must not be empty")
	}

	driver, err := database.ParseDriver(dbDriverText)
	if err != nil {
		return Config{}, err
	}
	if driver == database.DriverPostgres && strings.TrimSpace(dbDSN) == "" {
		return Config{}, errors.New("db-dsn is required for postgres (set MC_PANEL_DB_DSN or --db-dsn)")
	}
	if driver == database.DriverSQLite && strings.TrimSpace(dbDSN) == "" {
		dbDSN = "mc-panel.db"
	}

	var level slog.Level
	if err := level.UnmarshalText([]byte(strings.ToUpper(strings.TrimSpace(logLevelText)))); err != nil {
		return Config{}, fmt.Errorf("invalid log level %q: use debug, info, warn, or error", logLevelText)
	}

	return Config{
		HTTPAddr: httpAddr,
		Database: database.Config{Driver: driver, DSN: dbDSN},
		LogLevel: level,
	}, nil
}

func envOr(getenv func(string) string, key, fallback string) string {
	if value := strings.TrimSpace(getenv(key)); value != "" {
		return value
	}
	return fallback
}
