# Decisions

- **D1 — License:** Apache-2.0.
- **D2 — Runtime model:** The panel runs in Docker (primary) or as a standalone binary without Docker. Minecraft servers always run as Docker containers using the unmodified `itzg/docker-minecraft-server` image; there is no native Java server provider. Optional `mc-router` and `docker-mc-backup` integration is Docker-based. Standalone panel mode still needs access to Docker Engine.
- **D3 — Stack:** Go backend, Vue 3 + TypeScript + Vite frontend. Frontend assets are built into the Go binary.
- **D4 — Database:** Embedded SQLite by default; PostgreSQL optional, selectable by the operator from the start. Persistence and migrations must support both engines.
- **D5 — Repository:** `https://github.com/RobStar11/mc-panel`, default branch `main`, SHA-1 object format.
- **D6 — Internationalization baseline:** UI starts in English; all user-facing strings must be externalized from the start so additional locales can be added cleanly.
- **D7 — PR labels:** `type: feature`, `type: bug`, `type: refactor`, `type: docs`, `type: chore`, `type: security`; `area: backend`, `area: frontend`, `area: docker`, `area: database`, `area: i18n`, `area: ci`; `breaking-change`.
- **D8 — Branch protection:** `main` requires pull requests and blocks direct pushes for collaborators, with owner bypass.

## Open points

- Database access library and migration tooling for supporting SQLite and PostgreSQL.
- Internationalization library and backend message strategy.
