# Requirements

Web interface to administer Minecraft servers based on `itzg/docker-minecraft-server`.

## Functional scope

- Manage backups; optionally integrate `itzg/docker-mc-backup`.
- View server logs and send commands.
- Start, stop, and restart servers.
- Manage players: online players, ops, whitelist/blacklist, bans by username or IP.
- Browse and edit server files.
- Create, delete, import, and export servers.
- Manage modpacks, plugins, and vanilla servers.
- Set per-server resource limits (CPU, RAM, storage, etc.).
- Optional `itzg/mc-router` integration, operator-selectable.
- Live dashboard: per-server state, total and per-server host resource usage, and other relevant information.

## Product and engineering constraints

- The panel can run in Docker (primary mode) or as a standalone binary without Docker; standalone mode still requires Docker Engine access to manage the Minecraft servers.
- Minecraft servers always run as Docker containers using the unmodified `itzg/docker-minecraft-server` image. Optional `mc-router` and `docker-mc-backup` integration is also Docker-based.
- Must support x86 and ARM and multiple Linux distributions.
- Codebase must be easy for a human to understand and edit without an AI agent; organize logically.
- Open source; licensed under Apache-2.0.
- Database: embedded SQLite by default, with optional PostgreSQL selectable by the operator from the start.
- Credit `gentle-ai` and `itzg` in the README.
- Initial UI language is English; all user-facing text must be externalized so the panel can be translated into multiple languages.
- Markdown documentation, except agent-only files, must be precise, concise, and easy to read.
- Future features and changes are expected.

## Working process

- Do not make decisions autonomously. Ask the user before proposing or proceeding.
- Explain why a decision is good or bad before acting.
- Present alternatives with differences, pros, cons, and a recommendation.
- If creating a new repository is advisable, propose it.
- Save decisions and findings in Engram and in this repository.
- Never expose or commit sensitive information.
- Contributions prepared for the repository owner must not include AI/agent attribution, session identifiers, or co-author trailers; do not impose this on other contributors' own co-author choices.

## Verified upstream licenses

- `itzg/docker-minecraft-server`: Apache-2.0
- `itzg/mc-router`: MIT
- `itzg/docker-mc-backup`: MIT
