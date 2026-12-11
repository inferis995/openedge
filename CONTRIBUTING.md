# Contributing to OpenEdge

Thank you for helping. OpenEdge runs in plants and can write to PLCs, so a
change is judged first on what it does to a running plant: safety, tenant
isolation and backwards compatibility come before features.

## Before you start

- **Bugs and features**: open an issue with the matching template first, so
  the approach can be agreed before you write code.
- **Security issues**: never in a public issue. Follow [SECURITY.md](SECURITY.md).
- Read [docs/getting-started/ARCHITECTURE.md](docs/getting-started/ARCHITECTURE.md)
  and the guide of the module you are touching under [docs/](docs/README.md).

## Development setup

Requirements: Go (the version in `go.mod`), Node.js 22, Docker with Compose.

```bash
make start                       # the whole stack in Docker
cd services/web-ui && npm ci     # front-end dependencies
make hooks-install               # optional: git hooks (lefthook)
```

A realistic demo plant to work against: [scripts/demo](scripts/demo/README.md).

## Checks

Run what CI runs for the part you changed:

```bash
# Go
JWT_SECRET=local-test-secret-key-minimum-32-chars go build ./...
JWT_SECRET=local-test-secret-key-minimum-32-chars go test -race ./internal/... ./test/config/
golangci-lint run --timeout=5m --new-from-rev=origin/master ./internal/... ./test/...
make swagger                     # when you change swag annotations: commit docs/reference/api

# Front end
cd services/web-ui && npx tsc --noEmit && npm run lint && npm run test:run
```

The acceptance suites under `test/acceptance/` run the real services against
device simulators; CI runs them on every pull request.

## Conventions

- **Multi-tenancy**: every query is scoped by `org_id`, taken from the JWT
  (`middleware.GetOrganizationID`), never from a header or the body.
- **Database**: schema changes go in `internal/db/db.go` (`runAutoMigrations`),
  idempotent (`IF NOT EXISTS`). `migrations/*.sql` only seeds a new database:
  see [migrations/README.md](migrations/README.md).
- **MQTT topics** are built and parsed only in `internal/topics`.
- **Writes to devices** go through the platform's write path, audited.
- **Documentation**: a user-visible change updates the module's guide in
  `docs/` and adds an entry under `## [Unreleased]` in
  [CHANGELOG.md](CHANGELOG.md).
- Keep pull requests focused: one change, with its tests.

## Pull requests

1. Branch from `master` (`feat/…`, `fix/…`, `docs/…`, `chore/…`).
2. Fill in the pull request template: what, why, how it was tested.
3. CI must be green. A maintainer reviews; [CODEOWNERS](.github/CODEOWNERS)
   are requested automatically.

By contributing you agree that your contribution is licensed under the
[MIT License](LICENSE) and that you follow the
[Code of Conduct](CODE_OF_CONDUCT.md).
