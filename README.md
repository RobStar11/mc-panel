# mc-panel

Open-source web panel to manage Minecraft servers running on Docker with [`itzg/docker-minecraft-server`](https://github.com/itzg/docker-minecraft-server).

Planned features include backups, logs and console, start/stop/restart, player and ban management, file editing, modpack/plugin/vanilla server management, resource limits, server import/export, and a live dashboard. Optional [`itzg/mc-router`](https://github.com/itzg/mc-router) and [`itzg/docker-mc-backup`](https://github.com/itzg/docker-mc-backup) integration is also planned. See [requirements](docs/requirements.md).

## Status

Milestone 0 scaffold: Go API with health endpoint, embedded SQLite/PostgreSQL migrations, Docker Engine check, embedded Vue 3 UI, and English i18n resources. Multi-stage Dockerfile and Compose files are included. Server management features are not implemented yet. See [architecture](docs/architecture.md) and [decisions](docs/decisions.md).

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

### Run with Docker

```sh
docker compose up --build -d
curl http://localhost:8080/api/v1/health
```

The image builds the frontend and backend in stages and runs as a non-root user on a distroless runtime. SQLite data is stored in a named Compose volume. The default service does not mount the host Docker socket, so Docker reports as unavailable until Engine access is configured.

To use the local Docker Engine, add the opt-in socket override. Mounting the socket gives the container root-equivalent control over the host Docker daemon:

```sh
DOCKER_GID="$(stat -c '%g' /var/run/docker.sock)" \
  docker compose -f docker-compose.yml -f docker-compose.socket.yml up --build -d
```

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

Set `MC_PANEL_PORT` to change the host port (default `8080`), or `DOCKER_HOST` to use a remote Docker Engine. `docker compose down` stops the panel and keeps data; `docker compose down -v` also removes the data volume.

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

- `GET /api/v1/health` reports database and Docker status.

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
