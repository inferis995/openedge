## Cosa e perché

<!-- Cosa fa questa modifica e quale problema risolve. Collegare la issue: Closes #… -->

## Come è stata testata

<!-- Test unitari, suite di collaudo, verifiche manuali e su quale installazione. -->

## Checklist

- [ ] Filtrata per organizzazione (`org_id` dal JWT) dove legge o scrive dati
- [ ] Modifiche allo schema in `internal/db/db.go`, idempotenti
- [ ] Documentazione aggiornata (`docs/…`) e una voce sotto `## [Unreleased]` in `CHANGELOG.md` se gli utenti possono accorgersene
- [ ] `make swagger` eseguito se sono cambiate le annotazioni swag
- [ ] Nessun segreto, dato dei clienti o dato personale in codice, test o screenshot
