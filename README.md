# mc-panel

Open-source web panel to manage Minecraft servers running on Docker with [`itzg/docker-minecraft-server`](https://github.com/itzg/docker-minecraft-server).

Features include a live resource dashboard, server management (create, edit, delete, start, stop, restart with CPU/RAM limits and soft storage alerts), live logs and console, player moderation, and server file browsing/editing with upload and download; planned features include backups, modpack/plugin management, and server import/export. Optional [`itzg/mc-router`](https://github.com/itzg/mc-router) and [`itzg/docker-mc-backup`](https://github.com/itzg/docker-mc-backup) integration is also planned. See [requirements](docs/requirements.md).

## Status

Milestone 0 scaffold, authentication, M2 Docker inventory plus live dashboard, M3 server management, M4 logs and console, M5 players and moderation, and M6 server files: Go API with health endpoint, embedded SQLite/PostgreSQL migrations, Docker Engine check, managed-server reconciliation, host and per-server resource metrics, capacity accounting, server CRUD with stored definitions, container lifecycle operations, CPU/RAM limits, storage usage monitoring with alerts, SSE server log streaming with tail history and filters, a console command endpoint using `docker exec`, player moderation and server file endpoints, and a live Vue 3 dashboard, console view, players view, and files view with English i18n. First-run admin setup, sessions, CSRF protection, rate limiting, and security headers are included. Multi-stage Dockerfile and Compose files are included. See [architecture](docs/architecture.md) and [decisions](docs/decisions.md).

## Requirements

- Go 1.27.5+ for building the backend.
- Node.js 24+ and npm for the frontend.
- Docker Engine accessible through the Docker client environment (`DOCKER_HOST`, default local socket). The panel starts in a degraded state when Docker is unavailable.

## Development

Frontend checks and build:

```sh
cd web
npm ci
npm test
npm run typecheck
npm run build
```

Backend checks and full binary (build the frontend first so its assets are embedded):

```sh
go test ./...
cd web && npm run build && cd ..
go build -o mc-panel ./cmd/mc-panel
```

Run locally and open `http://localhost:8080`:

```sh
./mc-panel
```

For frontend hot reload, run `go run ./cmd/mc-panel` and `npm run dev` in `web/`; Vite proxies `/api` to port `8080`.

### First-run setup and authentication

On first start with an empty database, open the panel and create the local administrator account. Setup is available only until the first user exists; there are no default credentials. Complete setup before exposing the panel to a network.

- Passwords require at least 12 characters and are stored as PBKDF2-HMAC-SHA256 hashes.
- Sessions use an `HttpOnly`/`SameSite=Strict` cookie; authenticated mutations also require the `X-CSRF-Token` value returned by login or session lookup.
- `GET /api/v1/health` stays public; the management UI redirects to `/login` without a session.
- Users include a `role` field (`admin` initially) so additional users and roles can be added later.

To test the backend and frontend checks:

```sh
go test ./...
go vet ./...
cd web && npm test && npm run typecheck && npm run build
```

PostgreSQL integration tests run when `MC_PANEL_TEST_POSTGRES_DSN` is set to a `postgres://` URL; otherwise they are skipped. CI starts a temporary `postgres:17-alpine` service and runs them automatically.

### Server management

After signing in, create a server from the dashboard. New servers always store a complete definition: name, type (`VANILLA`, `PAPER`, `FABRIC`, `FORGE`, `NEOFORGE`, or `QUILT`), version (`LATEST` or a concrete version), EULA acceptance, a host port mapped to `25565/tcp`, optional CPU/RAM/storage limits, and environment variables. The API accepts multiple port mappings while the current UI exposes one host port. Containers run the unmodified `itzg/minecraft-server:latest` image, are named `mc-panel-<id>`, mount `mc-panel-data-<id>` at `/data`, and join the `mc-panel` bridge network. Panel-managed containers created before M3 without stored definitions remain visible and startable while their container exists, but are never recreated automatically.

CPU and memory limits are enforced against host capacity with a 10% growth margin; edit container configuration only while the server is stopped. Storage limits are soft: volume usage is monitored about every minute and the dashboard and server log warn when usage exceeds the limit, without a hard Docker quota. Deleting a server requires typing its exact name and optionally removes its data volume (checked by default).

### Logs and console

Open a server's **Console** from the dashboard at `/servers/:id/console`. The log panel streams Docker logs over SSE, shows the last 200 lines by default, supports a case-insensitive server-side substring filter, caps the browser history at about 1000 lines, and reconnects after errors. The command input is enabled only while the server container is running; Enter or **Send** posts to `POST /api/v1/servers/{id}/console`.

Console commands run through the unmodified image's `/usr/local/bin/mc-send-to-console` helper via `docker exec`, passed as a single argv argument with no shell, as the container `UID`. Managed containers set `CREATE_CONSOLE_IN_PIPE=true` (reserved against user environment variables) to enable the named pipe. RCON is not used. The panel never logs command content; command output appears in the server logs. Containers created before M4 recreate from their stored definition on the next start, preserving the data volume.

### Players and moderation

Open a server's **Players** from the dashboard at `/servers/:id/players`. The view shows online players (while running), the whitelist, operators, banned players, and banned IPs, with kick/remove/pardon actions per entry and forms to whitelist, op, ban, or ban an IP, with an optional ban reason. Actions follow the server state: while running they go through the server console, and while stopped they edit the server's data files directly (player names are resolved to UUIDs from the server's own cache or a profile lookup), so whitelist and bans can be prepared before the first start. All actions are idempotent.

### Server files

Open a server's **Files** from the dashboard at `/servers/:id/files` to browse its data directory, edit text files (saves are protected against overwriting changes made since the file was opened), download any file including binaries, and upload files into the current folder. Paths cannot escape the data directory and links inside it are not followed. Edits and uploads do not restart the server; configuration changes typically apply at the next start.

### Run with Docker

```sh
docker compose up --build -d
curl http://localhost:8080/api/v1/health
```

The image builds the frontend and backend in stages and runs as a non-root user on a distroless runtime. SQLite data is stored in a named Compose volume. No Docker socket is mounted by default, so Docker reports as unavailable until access to a dedicated Engine is configured.

### Docker Engine isolation

The panel must connect to a dedicated Docker Engine that runs only its containers. A shared host daemon or socket proxy is not a security boundary.

- Separate VM or host: run Docker Engine there and point `DOCKER_HOST` at it (for example `tcp://engine.example:2376` with `DOCKER_TLS_VERIFY=1` and a read-only `DOCKER_CERT_PATH` mount).
- Dedicated rootless daemon on the panel host: mount only that daemon's socket with the opt-in override. Do not mount the shared `/var/run/docker.sock`.

```sh
MC_PANEL_DOCKER_SOCKET="$XDG_RUNTIME_DIR/docker.sock" \
  DOCKER_GID="$(stat -c '%g' "$MC_PANEL_DOCKER_SOCKET")" \
  docker compose -f docker-compose.yml -f docker-compose.socket.yml up --build -d
```

Panel-managed containers carry the labels `mc-panel.managed=true` and `mc-panel.server-id=<id>`, are named `mc-panel-<id>`, use the shared bridge network `mc-panel`, and mount the named volume `mc-panel-data-<id>` at `/data`. The Docker adapter lists and inspects only containers with both labels and rejects actions on unowned containers. Labels are defense in depth, not a sandbox.

The panel reconciles labeled containers with the `servers` table on startup, on Docker container events, and every few seconds. Labeled containers without a stored row are registered automatically with the container name only as a compatibility path for pre-M3 containers; new servers are always created from stored definitions, and stored servers without a container appear as `missing`. When Docker Engine is unavailable the panel keeps running and the dashboard shows the Docker warning with unavailable metrics.

To use PostgreSQL instead of SQLite, set `POSTGRES_PASSWORD` and optionally `POSTGRES_USER` and `POSTGRES_DB` in `.env` or the shell, then start with the PostgreSQL override:

```sh
# .env (ignored by Git)
POSTGRES_PASSWORD=choose-a-strong-password
# Optional; these are the defaults:
# POSTGRES_USER=mcpanel
# POSTGRES_DB=mcpanel
```

```sh
docker compose -f docker-compose.yml -f docker-compose.postgres.yml up --build -d
```

The override adds a bundled PostgreSQL service and sets the panel database driver and DSN automatically. Data lives in a separate named volume. Start without the override to return to SQLite. URL-encode special characters in `POSTGRES_PASSWORD`.

Set `MC_PANEL_PORT` to change the host port (default `8080`). `docker compose down` stops the panel and keeps data; `docker compose down -v` also removes the data volume.

## Configuration

Flags take precedence over environment variables.

| Flag | Environment | Default | Description |
| --- | --- | --- | --- |
| `--http-addr` | `MC_PANEL_HTTP_ADDR` | `:8080` | HTTP listen address. |
| `--db-driver` | `MC_PANEL_DB_DRIVER` | `sqlite` | `sqlite` or `postgres`. |
| `--db-dsn` | `MC_PANEL_DB_DSN` | `mc-panel.db` (SQLite) | SQLite path or `file:` URI; PostgreSQL DSN (required for PostgreSQL). |
| `--log-level` | `MC_PANEL_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |

Docker connection settings use standard Docker environment variables: `DOCKER_HOST`, `DOCKER_TLS_VERIFY`, `DOCKER_CERT_PATH`, and `DOCKER_API_VERSION`.

## API

- `GET /api/v1/health` reports database and Docker status (public).
- `GET /api/v1/auth/status` reports whether initial setup is still required (public).
- `POST /api/v1/auth/setup` creates the initial administrator when no users exist.
- `POST /api/v1/auth/login` and `POST /api/v1/auth/logout` start and end a session.
- `GET /api/v1/auth/session` returns the current user and CSRF token (requires a session).
- `GET /api/v1/dashboard` returns the current dashboard snapshot with Docker status, host metrics, capacity, and servers (requires a session).
- `GET /api/v1/dashboard/stream` streams server-sent events with `snapshot` messages and `stats` deltas for running servers (requires a session).
- `GET /api/v1/servers` and `GET /api/v1/servers/{id}` return stored server definitions (requires a session).
- `POST /api/v1/servers` creates a server; `PUT /api/v1/servers/{id}` updates it; `DELETE /api/v1/servers/{id}?deleteVolume=true|false&confirm=<name>` deletes it after exact-name confirmation (requires a session and CSRF token).
- `POST /api/v1/servers/{id}/start`, `/stop`, and `/restart` start lifecycle operations (requires a session and CSRF token).
- `GET /api/v1/operations/{id}` returns the progress of an asynchronous operation created by the routes above (requires a session).

## How it works

See [architecture](docs/architecture.md) and [decisions](docs/decisions.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Credits

- [gentle-ai](https://github.com/Gentleman-Programming/gentle-ai) — project workflow and tooling.
- [itzg](https://github.com/itzg) — `docker-minecraft-server`, `mc-router`, and `docker-mc-backup`.

<a href="https://github.com/Gentleman-Programming/gentle-ai">
  <img width="220" src="https://raw.githubusercontent.com/Gentleman-Programming/gentle-ai/main/docs/assets/brand/built-with-gentle-ai.png" alt="Built with Gentle-AI" />
</a>

## License

Apache-2.0. See [LICENSE](LICENSE).
