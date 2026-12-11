# Contribuire a OpenEdge

Grazie per l'aiuto. OpenEdge gira negli stabilimenti e può scrivere sui PLC,
quindi una modifica si valuta prima di tutto per l'effetto che ha su un
impianto in funzione: sicurezza, isolamento dei tenant e retrocompatibilità
vengono prima delle nuove funzionalità.

## Prima di iniziare

- **Bug e funzionalità**: aprire prima una issue con il modello corrispondente,
  così l'approccio si concorda prima di scrivere codice.
- **Problemi di sicurezza**: mai in una issue pubblica. Seguire [SECURITY.md](SECURITY.md).
- Leggere [docs/getting-started/ARCHITECTURE.md](docs/getting-started/ARCHITECTURE.md)
  e la guida del modulo su cui si interviene, in [docs/](docs/README.md).

## Ambiente di sviluppo

Requisiti: Go (la versione in `go.mod`), Node.js 22, Docker con Compose.

```bash
make start                       # l'intero stack in Docker
cd services/web-ui && npm ci     # dipendenze del front-end
make hooks-install               # facoltativo: git hook (lefthook)
```

Un impianto dimostrativo realistico su cui lavorare: [scripts/demo](scripts/demo/README.md).

## Controlli

Eseguire quello che esegue la CI per la parte modificata:

```bash
# Go
JWT_SECRET=local-test-secret-key-minimum-32-chars go build ./...
JWT_SECRET=local-test-secret-key-minimum-32-chars go test -race ./internal/... ./test/config/
golangci-lint run --timeout=5m --new-from-rev=origin/master ./internal/... ./test/...
make swagger                     # se cambiano le annotazioni swag: fare commit di docs/reference/api

# Front-end
cd services/web-ui && npx tsc --noEmit && npm run lint && npm run test:run
```

Le suite di collaudo in `test/acceptance/` eseguono i servizi reali contro
simulatori di dispositivi; la CI le esegue a ogni pull request.

## Convenzioni

- **Multi-tenancy**: ogni query è filtrata per `org_id`, preso dal JWT
  (`middleware.GetOrganizationID`), mai da un header o dal body.
- **Database**: le modifiche allo schema vanno in `internal/db/db.go`
  (`runAutoMigrations`), idempotenti (`IF NOT EXISTS`). `migrations/*.sql`
  popola solo un database nuovo: vedere [migrations/README.md](migrations/README.md).
- **Topic MQTT**: si costruiscono e si interpretano solo in `internal/topics`.
- **Scritture sui dispositivi**: passano dal percorso di scrittura della
  piattaforma, sottoposto ad audit.
- **Documentazione**: una modifica visibile all'utente aggiorna la guida del
  modulo in `docs/` e aggiunge una voce sotto `## [Unreleased]` in
  [CHANGELOG.md](CHANGELOG.md).
- Pull request mirate: una modifica, con i suoi test.

## Pull request

1. Creare un branch da `master` (`feat/…`, `fix/…`, `docs/…`, `chore/…`).
2. Compilare il modello della pull request: cosa, perché, come è stata testata.
3. La CI deve essere verde. Un maintainer fa la revisione; i
   [CODEOWNERS](.github/CODEOWNERS) vengono richiesti automaticamente.

Contribuendo si accetta che il proprio contributo sia rilasciato con
[licenza MIT](LICENSE) e di rispettare il
[Codice di condotta](CODE_OF_CONDUCT.md).
