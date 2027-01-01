# Roadmap

Implementation milestones from the initial requirements. Each milestone closes with tests, documentation, externalized i18n strings, SQLite/PostgreSQL-compatible migrations, and no secrets in logs.

## M0 — Foundation (done)

- Go backend, health endpoint, SQLite/PostgreSQL migrations, Docker Engine check, embedded Vue 3 UI with i18n, Docker image, and Compose delivery.

## M1 — Authentication, sessions, and base CI (done)

- Access model: one local administrator with an `HttpOnly`/`SameSite` session cookie, password hashing, first-run setup, and room for later users and roles.
- Login/logout, protected routes, CSRF, rate limiting, security headers, and the login/setup screen.
- CI for `go vet`/`go test`, frontend tests/typecheck/build, Docker build, and PostgreSQL tests.
- Exit: no management route is accessible without a session; health stays public; auth and CSRF tests pass.

## M2 — Docker integration, inventory, and live dashboard (done)

- Container conventions: managed containers use `mc-panel-<id>`, labels `mc-panel.managed=true` and `mc-panel.server-id=<id>`, bridge network `mc-panel`, and volume `mc-panel-data-<id>` at `/data`; ownership is enforced on every list, inspect, and action.
- Docker isolation: use a dedicated Docker Engine per panel (separate VM or dedicated rootless daemon) through `DOCKER_HOST`; shared host daemons and socket proxies are unsupported.
- Docker adapter with a test-only fake: managed list/inspect containers, host info, stats with previous sample, and coalesced events.
- Persist `servers(id, name)` and reconcile it with Docker on startup, events, and a periodic timer; auto-register labeled containers and report missing or unknown state.
- Live dashboard: per-server state and CPU/RAM, host CPU/RAM/disk when available, capacity from reservations with a 10% margin, and SSE snapshots plus per-server stats deltas.
- Exit: managed containers are detected and updated without a refresh; Docker unavailability degrades cleanly.

## M3 — Servers: create, edit, delete, lifecycle, and limits (done)

- Add server CRUD with basic types/versions, ports, environment variables, and volumes; new servers always store complete definitions while legacy M2 rows remain readable.
- Create containers from the unmodified `itzg/docker-minecraft-server` image with stored configuration and automatic recreation when missing or changed.
- Add start/stop/restart, exact-name delete confirmation with optional data volume removal, and polled operation progress for long actions.
- Enforce CPU/RAM limits with serialized capacity checks; storage limits use soft monitoring and alerting from Docker volume usage, with no hard quota.
- Exit: created servers survive panel restarts, actions appear in the dashboard, and limits are enforced.

## M4 — Logs and console (done)

- Stream logs through the Docker API and SSE, with tail history and basic filters.
- Send console commands; decide the transport compatible with the unmodified image: RCON, `docker exec`, or stdin/attach.
- Exit: live logs and commands work without shell injection or credential exposure.

## M5 — Players and moderation (done)

- Manage online players, ops, whitelist, blacklist, and bans by username or IP.
- Decide the source of truth and behavior while a server is stopped: server files versus console commands.
- Exit: actions are idempotent, reflected on the server, and tested.

## M6 — Server files (done)

- Browse and edit text files inside the server data directory.
- Enforce path safety: block traversal and symlinks escaping the root; enforce size limits.
- Use atomic writes and detect concurrent changes; handle binary files.
- Decide whether upload/download is included in this milestone.
- Exit: edits persist, conflicts are detected, and negative access tests pass.

## M7 — Backups and `docker-mc-backup` integration

- Decide own-backup scope: manual/scheduled backups, retention, storage, and restore.
- Keep backups consistent: `save-off`/`save-all` or stop the server.
- Integrate optionally with `itzg/docker-mc-backup`: detect, configure, and show status without failing when absent.
- Exit: full backup/restore tested, with confirmation before restore.

## M8 — Types, modpacks, and plugins

- Manage `itzg` server types: vanilla, Paper, Fabric, Forge/NeoForge/Quilt, and modpacks.
- List/install/remove plugins or mods; decide between Modrinth/CurseForge integration or file-only management.
- Support version changes with warnings and restart.
- Exit: create/change server type and install/remove plugins/mods work.

## M9 — Import and export servers

- Export metadata, configuration, worlds, and mods to a portable archive.
- Import with validation, streaming for large files, and conflict resolution.
- Define an explicit policy for excluding or handling secrets.
- Exit: import/export round-trip in an isolated volume leaves no partial servers on failure.

## M10 — Optional `mc-router` integration

- Detect/configure the `itzg/mc-router` container, networks, and routing labels per server.
- Enable/disable routes from the UI.
- Exit: a route sends traffic to the correct server, and disabling it does not break servers.

## M11 — Hardening and release

- Publish multi-architecture images (amd64/arm64) from CI.
- Test migrations/upgrades on SQLite and PostgreSQL and run Linux smoke tests.
- Document installation, upgrades, panel backups, and close open points.
- Exit: reproducible image, green CI, and complete documentation.
