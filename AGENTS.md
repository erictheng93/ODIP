# Repository Guidelines

## Project Structure

This workspace contains the design and draft contracts for the real-time operations dashboard. The Go application and automated test suite are still planned.

- Open `Operations-Handbook.html` for the project overview.
- Start with `docs/Operations-PRD.md` for requirements. Consult `docs/Operations-Engineering.md` for architecture and `docs/Operations-Authz.md` for access rules.
- Keep the HTTP API in `contracts/openapi.yaml` and PostgreSQL schema changes in `db/migrations/`. Check ERP integration changes against `docs/M0-ERP-Contract.md`.

## Local Development and Validation

Run these commands from the repository root in PowerShell.

- `Start-Process .\Operations-Handbook.html` opens the handbook in your default browser.
- `npx @redocly/cli lint contracts/openapi.yaml` checks the API definition with an optional Node.js tool.
- `goose -dir db/migrations postgres "$env:TEST_DATABASE_URL" up` applies migrations with Goose. Point the variable at a disposable PostgreSQL 13+ database. Run the same command with `down` and then `up` to verify rollback and reapplication.

Once the Go module exists, run `go build ./...`, `go vet ./...`, and `go test ./...` from its root.

## Style and Naming

Write project documentation in Traditional Chinese and save files as UTF-8. Use two-space indentation in YAML and SQL column lists. Use `snake_case` for fields and five-digit migration prefixes such as `00002_add_index.sql`. Include both Goose Up and Down sections.

Preserve the distinction between `x-status: baseline` and `x-status: proposed`. Use RFC 3339 UTC timestamps and decimal strings for quantities. Derive the tenant from the authenticated session.

## Acceptance Testing

Map behavior changes to case IDs in `docs/Operations-Acceptance.md`. T01–T27 gate the pilot. Reset synthetic data between cases and use the ERP sandbox for fault tests. Record UI results, platform logs, and external business evidence together.

## Commits and Pull Requests

This workspace has no Git history to establish a convention. Use short imperative subjects such as `Document retry behavior for ERP posting`. In each pull request, link relevant backlog items, explain contract changes, and list checks run and cases still pending. Include screenshots for visible handbook changes.
