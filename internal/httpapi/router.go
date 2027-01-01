package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/RobStar11/mc-panel/internal/auth"
	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jmoiron/sqlx"
)

type DockerPinger interface {
	Ping(ctx context.Context) error
}

type Deps struct {
	DB        *sqlx.DB
	DBDriver  database.Driver
	Docker    DockerPinger
	Dashboard Dashboard
	Servers   ServerService
	Frontend  fs.FS
	Logger    *slog.Logger
	Shutdown  <-chan struct{}
}

func NewRouter(deps Deps) http.Handler {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	authStore := auth.NewStore(deps.DB, deps.DBDriver)
	limiter := newAttemptLimiter(authAttemptsLimit, authAttemptsWindow)
	serversAPI := serverAPI{service: deps.Servers, logger: logger, shutdown: deps.Shutdown}

	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(securityHeaders)
	router.Use(requestLogger(logger))
	router.Use(recoverer(logger))
	router.Use(middleware.CleanPath)

	router.Route("/api", func(r chi.Router) {
		r.Route("/v1", func(r chi.Router) {
			r.Get("/health", healthHandler(deps.DB, deps.DBDriver, deps.Docker, logger))
			r.Get("/auth/status", authStatusHandler(authStore, logger))
			r.Post("/auth/setup", authSetupHandler(authStore, limiter, logger))
			r.Post("/auth/login", authLoginHandler(authStore, limiter, logger))

			r.Group(func(r chi.Router) {
				r.Use(requireAuth(authStore, logger))
				r.Use(requireCSRF)
				r.Get("/auth/session", authSessionHandler())
				r.Post("/auth/logout", authLogoutHandler(authStore, logger))
				r.Get("/dashboard", dashboardSnapshotHandler(deps.Dashboard))
				r.Get("/dashboard/stream", dashboardStreamHandler(deps.Dashboard, deps.Shutdown, logger))
				r.Get("/servers", serversAPI.list)
				r.Post("/servers", serversAPI.create)
				r.Get("/servers/{id}", serversAPI.get)
				r.Put("/servers/{id}", serversAPI.update)
				r.Delete("/servers/{id}", serversAPI.delete)
				r.Post("/servers/{id}/start", serversAPI.start)
				r.Post("/servers/{id}/stop", serversAPI.stop)
				r.Post("/servers/{id}/restart", serversAPI.restart)
				r.Get("/servers/{id}/logs/stream", serversAPI.logs)
				r.Post("/servers/{id}/console", serversAPI.console)
				r.Get("/servers/{id}/players", serversAPI.players)
				r.Post("/servers/{id}/moderation", serversAPI.moderation)
				r.Get("/servers/{id}/files", serversAPI.listFiles)
				r.Get("/servers/{id}/files/content", serversAPI.readTextFile)
				r.Put("/servers/{id}/files/content", serversAPI.writeTextFile)
				r.Get("/servers/{id}/files/download", serversAPI.downloadFile)
				r.Post("/servers/{id}/files/upload", serversAPI.uploadFile)
				r.Get("/operations/{id}", serversAPI.operation)
			})

			r.NotFound(apiNotFound)
		})
		r.NotFound(apiNotFound)
	})

	router.Handle("/*", staticHandler(deps.Frontend))
	return router
}

func apiNotFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, errorResponse{Error: "not_found"})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += n
	return n, err
}

func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func requestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			recorder := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(recorder, r)

			status := recorder.status
			if status == 0 {
				status = http.StatusOK
			}
			logger.Info("http request",
				"request_id", middleware.GetReqID(r.Context()),
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"bytes", recorder.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		})
	}
}

func recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if recovered := recover(); recovered != nil {
					logger.Error("recovered panic",
						"request_id", middleware.GetReqID(r.Context()),
						"panic", recovered,
					)
					if recorder, ok := w.(*statusRecorder); ok && recorder.status != 0 {
						return
					}
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
