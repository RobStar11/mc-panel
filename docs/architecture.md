# Architecture

Current implementation through M2. Feature domains are added as milestones are implemented.

## Repository layout

```text
Dockerfile           multi-stage image: web build, Go build, distroless runtime
docker-compose.yml   Compose service with persistent data volume
docker-compose.postgres.yml  optional PostgreSQL service override
docker-compose.socket.yml  opt-in dedicated Docker Engine socket override
cmd/mc-panel/        Go entry point
internal/app/        startup, dependency wiring, graceful shutdown
internal/auth/       users, password hashing, and sessions
internal/config/     flags and environment configuration
internal/database/   connections and embedded migrations
internal/docker/     Docker Engine client
internal/httpapi/    HTTP routes, auth middleware, health and dashboard endpoints, embedded frontend serving
internal/monitor/    Docker reconciliation, host metrics, capacity, and dashboard event fan-out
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

- Go `net/http` with the `chi` router. REST endpoints live under `/api/v1`; server-sent events (SSE) carry live dashboard updates and are available for future logs and progress. JSON responses use stable status and error codes that the frontend translates.
- Configuration comes from environment variables and flags, with flags taking precedence. Secrets are not stored in the repository.
- Logging uses `log/slog` with structured text output.
- Startup opens and migrates the database, creates the Docker client, starts the monitor, and starts the HTTP server. Shutdown handles `SIGINT`/`SIGTERM` with a bounded drain and closes dashboard streams.
- The health endpoint checks database connectivity and Docker Engine reachability. Missing Docker makes the panel report a degraded state rather than preventing startup.
- Authentication starts with a single local administrator created by the first-run setup endpoint when the database has no users. `users.role` and server-side sessions provide the base for additional users and roles later. Passwords use PBKDF2-HMAC-SHA256 with per-user salts; session tokens are random and stored hashed in `sessions`. The `HttpOnly`/`SameSite=Strict` session cookie lasts 24 hours (`Secure` on direct TLS). Authenticated mutating routes require the `X-CSRF-Token` header, and login/setup attempts are rate-limited per IP. Protected API routes live in the authenticated router group; `GET /api/v1/health` and `GET /api/v1/auth/status` stay public. Responses include `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, and a Content Security Policy.

## Persistence

SQLite is embedded by default; PostgreSQL is optional and selectable through configuration. The optional `docker-compose.postgres.yml` override runs a bundled PostgreSQL service and configures the panel for it. The application database stores panel metadata and operational records. Minecraft server files, worlds, logs, and backups stay in Docker volumes or host directories.

- SQLite uses `modernc.org/sqlite` (pure Go, CGO-free, x86 and ARM) with WAL mode, a busy timeout, and foreign keys enabled per connection through the DSN.
- PostgreSQL uses `pgx/v5` through `database/sql`.
- Queries use `sqlx` with explicit SQL. Schema migrations use `goose` with embedded files in per-engine folders under `migrations/`. Migrations create `users` and `sessions` for authentication and `servers(id, name)` for managed server inventory in both engines. Container runtime state is derived from Docker, not persisted.

## Minecraft runtime

Every managed Minecraft server is a Docker container running the unmodified `itzg/docker-minecraft-server` image. The panel controls servers through the Docker Engine API using the official Moby Go client (`github.com/moby/moby/client`), configured from standard Docker environment variables. Optional `itzg/mc-router` and `itzg/docker-mc-backup` integration is also Docker-based.

The panel assumes a dedicated Docker Engine per panel (a separate VM or a dedicated rootless daemon); shared host daemons and socket proxies are unsupported. Panel-managed containers use the name `mc-panel-<id>`, labels `mc-panel.managed=true` and `mc-panel.server-id=<id>`, the shared bridge network `mc-panel`, and the named volume `mc-panel-data-<id>` at `/data`. The Docker adapter filters container lists by the labels and rejects inspect or actions on unowned containers as defense in depth.

## Monitoring and dashboard

`internal/monitor` reconciles the `servers` table with Docker containers on startup, on Docker container events, and on a periodic timer (about 5 seconds). Labeled containers without a stored row are auto-registered with the container name. Stored servers without a matching container appear as `missing`; when Docker is unavailable, stored servers appear as `unknown` and the panel keeps serving the UI.

The Docker adapter exposes host info, managed containers with limits, one-shot container stats with the previous sample, and a coalesced event signal. Per-server CPU is reported in cores with the limit percentage when present; memory subtracts inactive file cache. On Linux, host CPU and memory usage come from `/proc/stat` and `/proc/meminfo`, disk usage from `statfs` on Docker's root directory, and host totals from Docker `/info`. Unavailable metrics are sent as `null` and shown as `N/D`.

Capacity is computed from reservations, not live usage. Usable capacity is the host total minus a 10% growth margin; available capacity subtracts the hard CPU and memory limits of running managed servers. Servers without limits contribute no reservation and are flagged `No limit`. M2 only displays capacity; M3 enforces limits when creating and starting servers.

`GET /api/v1/dashboard` returns the current snapshot. `GET /api/v1/dashboard/stream` is an authenticated SSE stream: `snapshot` events send the full state on connect, on managed Docker events, and on a periodic resync, while `stats` events send per-server usage deltas for running servers about every 2 seconds. Both routes require a session; GET requests do not need CSRF.

## Frontend

Vue 3 + TypeScript + Vite built with npm. Vuetify (MIT) provides components and theme support, with configuration centralized in `web/src/plugins/vuetify.ts`; Pinia holds client state, Vue Router handles client-side routes, and a small `fetch` wrapper handles API requests. The build outputs to `web/dist`, which the Go binary embeds. The Go server serves static files and falls back to `index.html` for client-side routes without intercepting `/api`. During development, Vite proxies `/api` to the local Go server. The auth store loads the session, switches the login view to first-run setup when needed, and supplies the CSRF header; the router guard sends unauthenticated management routes to `/login`. The dashboard store loads the initial snapshot and opens the SSE stream, merges per-server stats deltas by `serverId`, and reconnects after stream errors. The Overview view shows Docker unavailability, host metrics, capacity, and server cards with externalized strings.

## Internationalization

The UI starts in English using `vue-i18n` with locale resources in `web/src/locales/`. All user-facing strings live in translation resources, not in components or handlers, so additional locale files can be added without restructuring the code. The backend returns stable codes and status values for the frontend to translate. Number, date, and unit formatting use locale-aware formatting.
