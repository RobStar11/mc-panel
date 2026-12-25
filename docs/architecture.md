# Architecture

Foundations decided so far. Implementation details will be added as the project is built.

## Panel

A single Go binary serves the API and the compiled Vue 3 + TypeScript frontend embedded as static assets. It runs in Docker (primary mode) or directly on the host. Standalone mode still requires access to a Docker Engine that runs the managed servers.

## Persistence

SQLite is embedded by default; PostgreSQL is optional and selectable through configuration. The persistence layer and migrations must support both engines.

The application database stores panel metadata and operational records. Minecraft server files, worlds, logs, and backups stay in Docker volumes or host directories.

## Minecraft runtime

Every managed Minecraft server is a Docker container running the unmodified `itzg/docker-minecraft-server` image. The panel controls servers through Docker Engine. Optional `itzg/mc-router` and `itzg/docker-mc-backup` integration is also Docker-based.

## Internationalization

The UI starts in English. All user-facing strings must live in translation resources, not in components or handlers, so additional locale files can be added without restructuring the code. Number, date, and unit formatting must be locale-aware. The exact frontend library and backend message strategy are pending a decision.
