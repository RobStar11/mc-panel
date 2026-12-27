# AGENTS.md

Project requirements are in `docs/requirements.md`, decisions in `docs/decisions.md`, and architecture in `docs/architecture.md`. Read them before acting.

## Non-negotiable rules

- Mandatory project skill: every agent must load and follow the project `ponytail` skill (`.opencode/skills/ponytail/SKILL.md`) on every task. Default level: `ultra`.
- Never decide autonomously. Ask the user for agreement before proposing or proceeding.
- Explain why a decision is good or bad before acting; offer alternatives with differences, pros, cons, and a recommendation.
- Save decisions and findings in Engram and in the repository.
- Never expose or include sensitive information: secrets, tokens, credentials, private data, local absolute paths, or session identifiers.
- Never add AI/agent attribution, co-author trailers, or session identifiers to commits, PRs, files, or comments for the repository owner. Do not add a repository-wide rule forbidding other contributors from choosing their own co-author trailers.
- Keep Markdown files precise, concise, and easy to read.
- Keep the codebase easy for a human to understand and edit without an AI agent.

## Project scope

Web panel to administer Minecraft servers running as Docker containers from the unmodified `itzg/docker-minecraft-server` image, with optional `itzg/mc-router` and `itzg/docker-mc-backup` integration. The panel runs in Docker (primary) or as a standalone binary; standalone mode still needs Docker Engine access. Must support x86 and ARM and multiple Linux distributions. See `docs/requirements.md`.

## Status

- Repository: `https://github.com/RobStar11/mc-panel`, branch `main`, SHA-1.
- License: Apache-2.0 (decided).
- Stack: Go backend (`net/http` + `chi`), Vue 3 + TypeScript + Vite frontend (decided).
- Database: SQLite default via `modernc.org/sqlite`, optional PostgreSQL via `pgx/v5`, `sqlx`, and `goose` migrations (decided).
- i18n: UI starts in English with `vue-i18n`; all user-facing strings must be externalized (decided).
- PR labels: `type:` and `area:` taxonomy plus `breaking-change` (decided; see `CONTRIBUTING.md`).
- Branch protection: `main` requires PRs and blocks direct pushes for collaborators, with owner bypass (decided).
- Milestone 0 scaffold implemented: API health endpoint, configuration, migrations, Docker client ping, embedded frontend, and initial tests.
- Docker delivery added: multi-stage Dockerfile, default Compose service, and opt-in socket override.

## Open points

See `docs/decisions.md`.
