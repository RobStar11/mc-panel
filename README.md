# mc-panel

<a href="https://github.com/Gentleman-Programming/gentle-ai">
  <img width="220" src="https://raw.githubusercontent.com/Gentleman-Programming/gentle-ai/main/docs/assets/brand/built-with-gentle-ai.png" alt="Built with Gentle-AI" />
</a>

Open-source web panel to manage Minecraft servers running on Docker with [`itzg/docker-minecraft-server`](https://github.com/itzg/docker-minecraft-server).

Planned features include backups, logs and console, start/stop/restart, player and ban management, file editing, modpack/plugin/vanilla server management, resource limits, server import/export, and a live dashboard. See [requirements](docs/requirements.md).

## Status

Initial project setup. Application scaffolding has not started.

## Dependencies

- Go backend and Vue 3 + TypeScript + Vite frontend; the frontend is built into the Go binary.
- Docker Engine to run and manage Minecraft server containers; the panel itself can run in Docker or as a standalone binary.
- Embedded SQLite by default, with optional PostgreSQL selectable by the operator.
- Optional [`itzg/mc-router`](https://github.com/itzg/mc-router) and [`itzg/docker-mc-backup`](https://github.com/itzg/docker-mc-backup) integration.

Build and development commands will be documented once the project scaffold exists.

## How it works

See [architecture](docs/architecture.md) and [decisions](docs/decisions.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Credits

- [gentle-ai](https://github.com/Gentleman-Programming/gentle-ai) — project workflow and tooling.
- [itzg](https://github.com/itzg) — `docker-minecraft-server`, `mc-router`, and `docker-mc-backup`.

## License

Apache-2.0. See [LICENSE](LICENSE).
