# Contributing

## Workflow

- Open a pull request against `main` and fill out the PR template.
- Keep each PR focused and include tests and documentation with behavior changes.
- Do not include secrets, credentials, private data, or session identifiers in commits, PRs, issues, or logs.
- User-facing text must use translation resources, not hardcoded strings.

## Pull request labels

Use one `type:` label and the applicable `area:` labels:

- **Type:** `type: feature`, `type: bug`, `type: refactor`, `type: docs`, `type: chore`, `type: security`
- **Area:** `area: backend`, `area: frontend`, `area: docker`, `area: database`, `area: i18n`, `area: ci`
- **Special:** `breaking-change`

## Development setup

Requires Go 1.27.5+, Node.js 24+, npm, and Docker Engine. See [README.md](README.md#development) for build, test, and run commands.
