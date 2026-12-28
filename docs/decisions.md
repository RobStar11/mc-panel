# Decisions

- **D1 — License:** Apache-2.0.
- **D2 — Runtime model:** The panel runs in Docker (primary) or as a standalone binary without Docker. Minecraft servers always run as Docker containers using the unmodified `itzg/docker-minecraft-server` image; there is no native Java server provider. Optional `mc-router` and `docker-mc-backup` integration is Docker-based. Standalone panel mode still needs access to Docker Engine.
- **D3 — Stack:** Go backend, Vue 3 + TypeScript + Vite frontend. Frontend assets are built into the Go binary.
- **D4 — Database:** Embedded SQLite by default; PostgreSQL optional, selectable by the operator from the start. Persistence and migrations must support both engines.
- **D5 — Repository:** `https://github.com/RobStar11/mc-panel`, default branch `main`, SHA-1 object format.
- **D6 — Internationalization baseline:** UI starts in English; all user-facing strings must be externalized from the start so additional locales can be added cleanly.
- **D7 — PR labels:** `type: feature`, `type: bug`, `type: refactor`, `type: docs`, `type: chore`, `type: security`; `area: backend`, `area: frontend`, `area: docker`, `area: database`, `area: i18n`, `area: ci`; `breaking-change`.
- **D8 — Branch protection:** `main` requires pull requests and blocks direct pushes for collaborators, with owner bypass.
- **D9 — HTTP stack:** Go standard `net/http` with the `chi` router; no full web framework. REST under `/api/v1`, with SSE planned for live updates.
- **D10 — Persistence tooling:** `database/sql` + `sqlx`, `goose` embedded migrations per engine, `modernc.org/sqlite` (pure Go) and `pgx/v5`.
- **D11 — Docker client:** Official Moby Go client (`github.com/moby/moby/client`) using standard Docker environment variables.
- **D12 — Frontend tooling:** npm, Vite, Vue Router, Pinia, Vuetify 4 (MIT) with theme support, and a small `fetch` wrapper; Vitest + Vue Test Utils + jsdom for tests.
- **D13 — Internationalization implementation:** `vue-i18n` with English (`en`) resources, stable backend codes, and locale-aware formatting.
- **D14 — Docker delivery:** Multi-stage image (Node frontend build, Go build, distroless non-root runtime) with `docker-compose.yml` storing SQLite in a named volume under `/data`. Docker Engine access uses standard Docker environment variables via `DOCKER_HOST`; the host Docker socket is not mounted by default and is available only through the explicit `docker-compose.socket.yml` override.
- **D15 — Agent skill:** Ponytail is vendored as a project skill at `.opencode/skills/ponytail/SKILL.md` (MIT, from `@dietrichgebert/ponytail` 5.4.0) and is mandatory for all agents through `AGENTS.md`; default level `full`.
- **D16 — PostgreSQL Compose option:** The default `docker-compose.yml` remains SQLite-only. `docker-compose.postgres.yml` adds a bundled PostgreSQL service and sets the panel driver and DSN from `POSTGRES_USER`, `POSTGRES_PASSWORD`, and `POSTGRES_DB`; the README documents the optional credentials.
- **D17 — Docker isolation:** The panel connects only to a dedicated Docker Engine per panel through `DOCKER_HOST` (a separate VM or a dedicated rootless daemon); shared host daemons and socket proxies are unsupported, and `docker-compose.socket.yml` mounts a dedicated Engine socket. Panel-managed containers carry `mc-panel.managed=true` and `mc-panel.server-id=<id>` labels; the Docker adapter filters lists by labels and rejects inspect or actions on unowned containers as defense in depth.
- **D18 — Authentication and authorization:** Start with one local administrator created through a first-run setup endpoint; no default credentials. `users` includes a `role` column and sessions are stored server-side so additional users and roles can be added later. Passwords use PBKDF2-HMAC-SHA256 (600,000 iterations, per-user salt); sessions use an `HttpOnly`/`SameSite=Strict` cookie with a hashed session token, 24-hour lifetime, and `Secure` when served directly over TLS. Authenticated mutations require the per-session `X-CSRF-Token` header; login/setup are rate-limited per IP and responses include security headers.
- **D19 — CI:** GitHub Actions runs Go vet/tests (including PostgreSQL integration tests against a temporary `postgres:17-alpine` service), frontend tests/typecheck/build, and a Docker image build on pushes to `main` and pull requests. PostgreSQL integration tests are skipped locally unless `MC_PANEL_TEST_POSTGRES_DSN` is set.

## Open points

- None.
