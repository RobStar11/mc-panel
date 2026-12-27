# Architecture

Milestone 0 foundation. Feature domains are added as they are implemented.

## Repository layout

```text
Dockerfile           multi-stage image: web build, Go build, distroless runtime
docker-compose.yml   Compose service with persistent data volume
docker-compose.postgres.yml  optional PostgreSQL service override
docker-compose.socket.yml  opt-in dedicated Docker Engine socket override
cmd/mc-panel/        Go entry point
internal/app/        startup, dependency wiring, graceful shutdown
internal/config/     flags and environment configuration
internal/database/   connections and embedded migrations
internal/docker/     Docker Engine client
internal/httpapi/    HTTP routes, health endpoint, embedded frontend serving
migrations/          SQL migrations per engine (sqlite, postgres)
web/                 Vue 3 + TypeScript + Vite frontend
  src/api/           fetch client and API types
  src/locales/       translation resources
  src/plugins/       Vuetify setup and theme configuration
  src/router/        Vue Router routes
  src/stores/        Pinia stores
  src/views/         route views
```

## Panel

A single Go binary serves the API and the compiled Vue 3 + TypeScript frontend embedded as static assets. It runs in Docker (primary mode) or directly on the host. Standalone mode still requires access to a Docker Engine that runs the managed servers.

The Docker image is built in stages: Node builds the frontend, Go builds the binary with the embedded assets, and the runtime is distroless and non-root. Panel data lives under `/data` on a named Compose volume. No Docker socket is mounted by default. The panel connects to a dedicated Docker Engine through `DOCKER_HOST`; the opt-in socket override is only for a dedicated Engine's socket, such as a dedicated rootless daemon.

## Backend

- Go `net/http` with the `chi` router. REST endpoints live under `/api/v1`; server-sent events (SSE) are planned for logs, metrics, and long-running progress. JSON responses use stable status and error codes that the frontend translates.
- Configuration comes from environment variables and flags, with flags taking precedence. Secrets are not stored in the repository.
- Logging uses `log/slog` with structured text output.
- Startup opens and migrates the database, creates the Docker client, and starts the HTTP server. Shutdown handles `SIGINT`/`SIGTERM` with a bounded drain.
- The current health endpoint checks database connectivity and Docker Engine reachability. Missing Docker makes the panel report a degraded state rather than preventing startup.

## Persistence

SQLite is embedded by default; PostgreSQL is optional and selectable through configuration. The optional `docker-compose.postgres.yml` override runs a bundled PostgreSQL service and configures the panel for it. The application database stores panel metadata and operational records. Minecraft server files, worlds, logs, and backups stay in Docker volumes or host directories.

- SQLite uses `modernc.org/sqlite` (pure Go, CGO-free, x86 and ARM) with WAL mode, a busy timeout, and foreign keys enabled per connection through the DSN.
- PostgreSQL uses `pgx/v5` through `database/sql`.
- Queries use `sqlx` with explicit SQL. Schema migrations use `goose` with embedded files in per-engine folders under `migrations/`. The baseline migration is empty; feature schemas arrive with their features.

## Minecraft runtime

Every managed Minecraft server is a Docker container running the unmodified `itzg/docker-minecraft-server` image. The panel controls servers through the Docker Engine API using the official Moby Go client (`github.com/moby/moby/client`), configured from standard Docker environment variables. Optional `itzg/mc-router` and `itzg/docker-mc-backup` integration is also Docker-based.

The panel assumes a dedicated Docker Engine per panel (a separate VM or a dedicated rootless daemon); shared host daemons and socket proxies are unsupported. Panel-managed containers carry `mc-panel.managed=true` and `mc-panel.server-id=<id>` labels. The Docker adapter filters container lists by these labels and rejects inspect or actions on unowned containers as defense in depth.

## Frontend

Vue 3 + TypeScript + Vite built with npm. Vuetify (MIT) provides components and theme support, with configuration centralized in `web/src/plugins/vuetify.ts`; Pinia holds client state, Vue Router handles client-side routes, and a small `fetch` wrapper handles API requests. The build outputs to `web/dist`, which the Go binary embeds. The Go server serves static files and falls back to `index.html` for client-side routes without intercepting `/api`. During development, Vite proxies `/api` to the local Go server.

## Internationalization

The UI starts in English using `vue-i18n` with locale resources in `web/src/locales/`. All user-facing strings live in translation resources, not in components or handlers, so additional locale files can be added without restructuring the code. The backend returns stable codes and status values for the frontend to translate. Number, date, and unit formatting use locale-aware formatting.
