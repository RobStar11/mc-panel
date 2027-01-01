# Architecture

Current implementation through M6. Feature domains are added as milestones are implemented.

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
internal/docker/     Docker Engine client: containers, logs, console exec, and server data files
internal/httpapi/    HTTP routes, auth middleware, health, dashboard, server, log stream, console, players, files, and operation endpoints, embedded frontend serving
internal/monitor/    Docker reconciliation, host and volume metrics, capacity, and dashboard event fan-out
internal/servers/    server definitions, validation, store, lifecycle service, and operation manager
migrations/          SQL migrations per engine (sqlite, postgres)
web/                 Vue 3 + TypeScript + Vite frontend
  src/api/           fetch client and API types
  src/components/    shared UI components such as the operation dialog
  src/composables/   reusable view logic such as operation polling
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

- Go `net/http` with the `chi` router. REST endpoints live under `/api/v1`; server-sent events (SSE) carry live dashboard updates and server logs; long server operations are polled. JSON responses use stable status and error codes that the frontend translates.
- Configuration comes from environment variables and flags, with flags taking precedence. Secrets are not stored in the repository.
- Logging uses `log/slog` with structured text output.
- Startup opens and migrates the database, creates the Docker client, starts the monitor, and starts the HTTP server. Shutdown handles `SIGINT`/`SIGTERM` with a bounded drain and closes dashboard streams.
- The health endpoint checks database connectivity and Docker Engine reachability. Missing Docker makes the panel report a degraded state rather than preventing startup.
- Authentication starts with a single local administrator created by the first-run setup endpoint when the database has no users. `users.role` and server-side sessions provide the base for additional users and roles later. Passwords use PBKDF2-HMAC-SHA256 with per-user salts; session tokens are random and stored hashed in `sessions`. The `HttpOnly`/`SameSite=Strict` session cookie lasts 24 hours (`Secure` on direct TLS). Authenticated mutating routes require the `X-CSRF-Token` header, and login/setup attempts are rate-limited per IP. Protected API routes live in the authenticated router group; `GET /api/v1/health` and `GET /api/v1/auth/status` stay public. Responses include `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, and a Content Security Policy.

## Persistence

SQLite is embedded by default; PostgreSQL is optional and selectable through configuration. The optional `docker-compose.postgres.yml` override runs a bundled PostgreSQL service and configures the panel for it. The application database stores panel metadata and operational records. Minecraft server files, worlds, logs, and backups stay in Docker volumes or host directories.

- SQLite uses `modernc.org/sqlite` (pure Go, CGO-free, x86 and ARM) with WAL mode, a busy timeout, and foreign keys enabled per connection through the DSN.
- PostgreSQL uses `pgx/v5` through `database/sql`.
- Queries use `sqlx` with explicit SQL. Schema migrations use `goose` with embedded files in per-engine folders under `migrations/`. Migrations create `users` and `sessions` for authentication and server definitions for both engines. Migration `00004_server_config.sql` extends `servers` with nullable `type`, `version`, `cpu_limit_cores`, `memory_limit_bytes`, and `storage_limit_bytes`, enforces unique names, and adds `server_ports(server_id, container_port, protocol, host_port)` with unique `(protocol, host_port)` plus `server_env_vars(server_id, key, value)`; child rows cascade on server delete. Pre-M3 rows remain valid with nullable configuration fields and are reported as unconfigured via `configured=false`. Container runtime state is still derived from Docker, not persisted; stored definitions let the panel recreate containers when needed.

## Minecraft runtime

Every managed Minecraft server is a Docker container running the unmodified `itzg/docker-minecraft-server` image. The panel controls servers through the Docker Engine API using the official Moby Go client (`github.com/moby/moby/client`), configured from standard Docker environment variables. Optional `itzg/mc-router` and `itzg/docker-mc-backup` integration is also Docker-based.

The panel assumes a dedicated Docker Engine per panel (a separate VM or a dedicated rootless daemon); shared host daemons and socket proxies are unsupported. Panel-managed containers use the name `mc-panel-<id>`, labels `mc-panel.managed=true`, `mc-panel.server-id=<id>`, and `mc-panel.config-hash=<sha256>`, the shared bridge network `mc-panel`, and the named volume `mc-panel-data-<id>` at `/data`; the image stays the unmodified `itzg/minecraft-server:latest`. The Docker adapter filters container lists by the labels, rejects inspect or actions on unowned containers, and rejects removal of volumes not named for panel data as defense in depth.

New servers always start from a complete stored definition; `monitor` auto-registration of labeled containers without a row remains only a compatibility path for containers created before M3. Containers are configured with `EULA=TRUE`, `TYPE`, `VERSION`, `MEMORY` at 80% of the RAM limit in MiB, `SERVER_PORT=25565`, `CREATE_CONSOLE_IN_PIPE=true`, sorted user environment variables, `NanoCPUs` for the CPU limit, equal memory and swap limits, and a 75-second stop timeout. The config hash covers image, environment, ports, and container limits, excluding the display name and the soft storage limit. Port mappings are stored per `(container_port, protocol)` and passed as all bindings to Docker; the API accepts a list requiring one `25565/tcp` mapping, while the current UI exposes one configurable host port. Reserved env keys (`EULA`, `TYPE`, `VERSION`, `MEMORY`, `SERVER_PORT`, `CREATE_CONSOLE_IN_PIPE`) are rejected case-insensitively and raw env values are never logged.

## Monitoring and dashboard

`internal/monitor` reconciles the `servers` table with Docker containers on startup, on Docker container events, and on a periodic timer (about 5 seconds). Labeled containers without a stored row are auto-registered with the container name only as a compatibility path for pre-M3 containers. Stored servers without a matching container appear as `missing`; when Docker is unavailable, stored servers appear as `unknown` and the panel keeps serving the UI.

The Docker adapter exposes host info, managed containers with limits, one-shot container stats with the previous sample, and a coalesced event signal. Per-server CPU is reported in cores with the limit percentage when present; memory subtracts inactive file cache. On Linux, host CPU and memory usage come from `/proc/stat` and `/proc/meminfo`, disk usage from `statfs` on Docker's root directory, and host totals from Docker `/info`. Unavailable metrics are sent as `null` and shown as `N/D`.

Capacity is computed from reservations, not live usage. Usable capacity is the host total minus a 10% growth margin; available capacity subtracts the hard CPU and memory limits of running managed servers. Servers without limits contribute no reservation and are flagged `No limit`. M3 enforces those limits on create and start; restart checks exclude the server's own running reservation.

Storage limits are soft: the monitor polls Docker `/system/df` for local `mc-panel-data-<id>` volume usage about every 60 seconds, merges it into dashboard snapshots, and raises a visible dashboard alert and a server-log warning when usage exceeds a configured limit. No hard Docker quota is applied. Unavailable volume usage is reported as unavailable (`N/D`).

`GET /api/v1/dashboard` returns the current snapshot. `GET /api/v1/dashboard/stream` is an authenticated SSE stream: `snapshot` events send the full state on connect, on managed Docker events, and on a periodic resync, while `stats` events send per-server usage deltas for running servers about every 2 seconds. Both routes require a session; GET requests do not need CSRF.

## Server management

`internal/servers` owns server definitions, validation, persistence, and lifecycle orchestration. Authenticated routes expose `GET/POST /api/v1/servers`, `GET/PUT/DELETE /api/v1/servers/{id}`, `POST /api/v1/servers/{id}/start|stop|restart`, and `GET /api/v1/operations/{id}`; mutations require the session CSRF token. Create, delete, start, stop, and restart return `202` with an operation that the UI polls about every 500 ms. Phases are `queued`, `pulling_image`, `ensuring_network`, `creating_volume`, `creating_container`, `starting`, `stopping`, `removing_container`, `removing_volume`, `done`, and `failed`.

Operations are single-flight per server and capacity checks are serialized. Create validates configuration and capacity, stores the row, ensures the image, network, and volume, creates a stopped container, and cleans up the row and any volume it created on failure while preserving pre-existing volumes. Start rechecks capacity and recreates a missing or hash-mismatched container for configured servers; legacy unconfigured rows only start an existing container. Update always allows name changes and permits container-affecting changes only while the container is stopped (`409 server_running`), with stored changes applied on the next start. Delete requires `confirm` matching the exact server name, removes the container, optionally removes the data volume when `deleteVolume=true`, and then removes the database row.

The UI adds create/edit forms, dashboard lifecycle actions, a delete confirmation dialog with volume deletion checked by default, an operation progress dialog, and storage usage and exceeded alerts. All user-facing strings remain externalized in `web/src/locales/`.

## Logs and console

`GET /api/v1/servers/{id}/logs/stream` is an authenticated SSE route backed by Docker `ContainerLogs` (stdout and stderr, follow) demultiplexed with `stdcopy`. It accepts `tail` (default 200, range 1-2000) and an optional case-insensitive `search` substring up to 200 characters, verifies server existence and container ownership, caps lines at 16 KiB, and emits `{type:"log", data:{stream, line}}` events. Stopped containers still serve historical logs; disconnect or shutdown cancels the Docker stream.

`POST /api/v1/servers/{id}/console` is authenticated and CSRF-protected. It validates a trimmed single-line command of 1-1024 characters without control characters, requires a running container, and sends it through `docker exec` of `/usr/local/bin/mc-send-to-console` as one argv element with no shell, running as the container `UID` (default 1000). Containers set `CREATE_CONSOLE_IN_PIPE=true` so the image creates the console named pipe. Exec is detached, inspected with a 10-second timeout, and checked for exit code 0; missing pipe configuration or helper failure maps to `409 console_unavailable`. Command content is never written to panel logs or errors, while command output appears in server logs.

The frontend adds a `/servers/:id/console` view linked from each dashboard server card. It streams logs with connection status, reconnect and retry, a server-side text filter, auto-scroll, and a local cap of about 1000 lines; the command input submits on Enter/Send and stays disabled unless the dashboard store reports the server as running. No new frontend dependencies or database migrations are required.

## Players and moderation

`GET /api/v1/servers/{id}/players` returns `{running, online, whitelist, ops, bannedPlayers, bannedIps}`. The four lists are read from the standard `/data` JSON files inside the container through the Docker copy API (`CopyFromContainer`, tar extraction, 1 MiB cap, fixed paths under `/data`) with the usual ownership checks; missing files read as empty lists. When the server is running, the online list comes from issuing the vanilla `list` console command and polling recent logs for the newest `players online:` line.

`POST /api/v1/servers/{id}/moderation` applies one idempotent action (`kick`, `op`, `deop`, `whitelist_add`, `whitelist_remove`, `ban`, `pardon`, `ban_ip`, `pardon_ip`) with `{action, target, reason?}`. The action follows server state (decision D23): running servers receive the equivalent console command through the M4 exec transport; stopped servers get their `/data` JSON files rewritten, with player UUIDs resolved from `usercache.json` or PlayerDB and `white-list=true` ensured in `server.properties` on whitelist additions. Writes go through `CopyToContainer` as a tar entry owned by the container `UID`/`GID`. Validation (Minecraft username shape, `netip` parsing, single-line reason up to 200 characters) and the no-content-logging rule match the console endpoints. The frontend adds a `/servers/:id/players` view linked from each dashboard server card, with per-list remove/pardon/kick actions, add forms for players and IPs, a shared optional ban reason, and refresh after every action. No database migration or new frontend dependencies are required.

## Server files

`GET /api/v1/servers/{id}/files?path=` lists one level of the data directory as `{path, entries:[{path,name,dir,size,symlink}], truncated}` from a throwaway read-only helper container running `find -maxdepth 1` over the data volume, with capped output (decision D24). `GET .../files/content?path=` returns editable text (valid UTF-8, no NUL, 1 MiB cap) with its SHA-256; `PUT .../files/content` requires the matching hash and returns `409 file_changed` on stale saves, with the empty-content hash creating new files. `GET .../files/download?path=` streams any file up to 64 MiB as an octet-stream attachment. `POST .../files/upload` accepts multipart `path` (target directory) plus `file`, capped at 64 MiB before reading, and overwrites existing files; nested uploads carry parent directory entries in the tar. All operations stat-check every path component and reject symlink components (`symlink_not_allowed`), validate paths segment by segment inside `/data`, reuse the container ownership checks, and never log file contents. The frontend adds a `/servers/:id/files` view linked from each dashboard server card: current-folder listing with up/refresh, text editor with save, binary notice with download, per-entry downloads, and upload into the current folder. No database migration or new frontend dependencies are required.

## Frontend

Vue 3 + TypeScript + Vite built with npm. Vuetify (MIT) provides components and theme support, with configuration centralized in `web/src/plugins/vuetify.ts`; Pinia holds client state, Vue Router handles client-side routes, and a small `fetch` wrapper handles API requests. The build outputs to `web/dist`, which the Go binary embeds. The Go server serves static files and falls back to `index.html` for client-side routes without intercepting `/api`. During development, Vite proxies `/api` to the local Go server. The auth store loads the session, switches the login view to first-run setup when needed, and supplies the CSRF header; the router guard sends unauthenticated management routes to `/login`. The dashboard store loads the initial snapshot and opens the SSE stream, merges per-server stats deltas by `serverId`, and reconnects after stream errors. The Overview view shows Docker unavailability, host metrics, capacity, server cards with CPU/memory/storage usage and limits, storage-exceeded alerts, lifecycle actions, delete confirmation, and operation progress polling; create/edit routes share `ServerFormView` with externalized English strings.

## Internationalization

The UI starts in English using `vue-i18n` with locale resources in `web/src/locales/`. All user-facing strings live in translation resources, not in components or handlers, so additional locale files can be added without restructuring the code. The backend returns stable codes and status values for the frontend to translate. Number, date, and unit formatting use locale-aware formatting.
