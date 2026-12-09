## What and why

<!-- What this change does and the problem it solves. Link the issue: Closes #… -->

## How it was tested

<!-- Unit tests, acceptance suite, manual checks on which deployment. -->

## Checklist

- [ ] Scoped by organization (`org_id` from the JWT) where it reads or writes data
- [ ] Schema changes in `internal/db/db.go`, idempotent
- [ ] Docs updated (`docs/…`) and an entry under `## [Unreleased]` in `CHANGELOG.md` if users can notice it
- [ ] `make swagger` run if swag annotations changed
- [ ] No secrets, customer data or personal data in code, tests or screenshots
