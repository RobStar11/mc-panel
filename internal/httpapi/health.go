package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/jmoiron/sqlx"
)

const healthCheckTimeout = 2 * time.Second

type healthResponse struct {
	Status     string           `json:"status"`
	Components healthComponents `json:"components"`
}

type healthComponents struct {
	Database componentHealth `json:"database"`
	Docker   componentHealth `json:"docker"`
}

type componentHealth struct {
	Status string `json:"status"`
	Engine string `json:"engine,omitempty"`
}

func healthHandler(db *sqlx.DB, driver database.Driver, docker DockerPinger, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		response := healthResponse{
			Status: "ok",
			Components: healthComponents{
				Database: componentHealth{Status: "ok", Engine: string(driver)},
				Docker:   componentHealth{Status: "ok"},
			},
		}
		statusCode := http.StatusOK

		dbCtx, dbCancel := context.WithTimeout(r.Context(), healthCheckTimeout)
		defer dbCancel()
		if db == nil {
			response.Components.Database.Status = "error"
			response.Status = "unhealthy"
			statusCode = http.StatusServiceUnavailable
		} else if err := db.PingContext(dbCtx); err != nil {
			logger.Error("database health check failed", "error", err)
			response.Components.Database.Status = "error"
			response.Status = "unhealthy"
			statusCode = http.StatusServiceUnavailable
		}

		if docker == nil {
			response.Components.Docker.Status = "unavailable"
		} else {
			dockerCtx, dockerCancel := context.WithTimeout(r.Context(), healthCheckTimeout)
			err := docker.Ping(dockerCtx)
			dockerCancel()
			if err != nil {
				logger.Debug("docker health check failed", "error", err)
				response.Components.Docker.Status = "unavailable"
			}
		}

		if response.Components.Docker.Status != "ok" && statusCode == http.StatusOK {
			response.Status = "degraded"
		}

		writeJSON(w, statusCode, response)
	}
}
