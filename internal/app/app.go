package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/RobStar11/mc-panel/internal/config"
	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/docker"
	"github.com/RobStar11/mc-panel/internal/httpapi"
	"github.com/RobStar11/mc-panel/internal/monitor"
	"github.com/RobStar11/mc-panel/internal/servers"
	"github.com/RobStar11/mc-panel/web"
)

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}

	db, err := database.Open(ctx, cfg.Database)
	if err != nil {
		return err
	}
	defer db.Close()

	applied, err := database.Migrate(ctx, db, cfg.Database.Driver, logger)
	if err != nil {
		return err
	}
	logger.Info("database ready",
		"driver", string(cfg.Database.Driver),
		"migrations_applied", applied,
	)

	var dockerPinger httpapi.DockerPinger
	var monitorDocker monitor.Docker
	var serverDocker servers.Docker
	dockerClient, err := docker.New("mc-panel")
	if err != nil {
		logger.Warn("docker client unavailable", "error", err)
	} else {
		defer dockerClient.Close()
		dockerPinger = dockerClient
		monitorDocker = dockerClient
		serverDocker = dockerClient
	}

	monitorCtx, stopMonitor := context.WithCancel(ctx)
	defer stopMonitor()
	monitorInstance := monitor.New(db, cfg.Database.Driver, monitorDocker, logger)
	monitorInstance.Start(monitorCtx)

	serverStore := servers.NewStore(db, cfg.Database.Driver)
	serverService := servers.NewService(ctx, serverStore, serverDocker, monitorInstance, logger)

	streamShutdown := make(chan struct{})
	handler := httpapi.NewRouter(httpapi.Deps{
		DB:        db,
		DBDriver:  cfg.Database.Driver,
		Docker:    dockerPinger,
		Dashboard: monitorInstance,
		Servers:   serverService,
		Frontend:  web.Dist(),
		Logger:    logger,
		Shutdown:  streamShutdown,
	})

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http server listening", "addr", cfg.HTTPAddr)
		errCh <- server.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		close(streamShutdown)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}
}
