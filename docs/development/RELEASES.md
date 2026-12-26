# Rilasci, canali e verifica

Come viene versionato OpenEdge, quale tag d'immagine usare, come si prepara un
rilascio e come verificare che ciò che si installa sia ciò che questo
repository ha compilato. Gestione delle vulnerabilità e procedura del Cyber
Resilience Act: [SECURITY.md](../../SECURITY.md).

## Versioni

OpenEdge segue il [Semantic Versioning](https://semver.org): `MAJOR.MINOR.PATCH`.

- **MAJOR**: un aggiornamento richiede azioni oltre al pull delle nuove
  immagini (un'API rimossa, una configurazione da cambiare). Il CHANGELOG lo
  elenca sotto `Changed (action may be needed)`.
- **MINOR**: funzionalità; migrazioni del database che girano da sole.
- **PATCH**: solo correzioni. Le correzioni di sicurezza su una linea LTS sono
  patch release.

core-api non si avvia su un database già migrato da una MAJOR più recente della
sua; tra MINOR e PATCH della stessa MAJOR non fa controlli.

La versione deriva da un **tag git annotato `vX.Y.Z`** su `master` (o su un
branch LTS, per un backport). `vX.Y.Z-rc.N` è una pre-release: compilata,
firmata, pubblicata solo con il proprio tag, mai su un canale.

La build la incorpora in ogni eseguibile e nella web UI
(`internal/version`, `-ldflags -X …`; `vite.config.ts` per la UI). Dove
leggerla:

| Dove | Come |
|---|---|
| Server | `GET /api/system/version` (qualsiasi utente autenticato), il campo `version` di `GET /api/health/detailed`, `core-api --version` |
| CLI | `openedge version` (chiede anche al server a cui è collegata), `openedge --version` |
| Web UI | pagina Impostazioni, sotto il titolo: versione della UI · versione del server |
| Ogni servizio | la prima riga di log: `[openedge] <binary> version 3.21.0 (abc1234def01)` |
| Edge box | driver-manager riporta la versione della sua build nell'heartbeat quando `AGENT_VERSION` non è impostato a una versione reale |
| Immagini | etichetta `org.opencontainers.image.version` |

Una build che non proviene da un tag lo dichiara: `make` e il test di
aggiornamento usano `git describe` (`3.20.1-315-ga938095`), un semplice
`go build` o `docker build` riporta `dev`. `"release": false` in
`/api/system/version` segnala entrambi i casi.

## Canali

Le immagini sono pubblicate su `ghcr.io/inferis995/openedge-<service>`
(`core-api`, `web-ui`, `driver-manager`, `engine-historian`, `driver-*`,
`protocol-server`, `ot-sensor`, `forecaster`).
Ogni rilascio aggiunge questi tag:

| Tag | Si sposta su | Da usare per |
|---|---|---|
| `:X.Y.Z` | non si sposta mai | fissare un'installazione a un rilascio preciso (consigliato in produzione) |
| `:X.Y` | l'ultima patch di quella linea | ricevere le patch automaticamente |
| `:stable`, `:latest` | l'ultimo rilascio | cloud e installazioni che seguono la cadenza mensile |
| `:lts` | l'ultimo rilascio della linea LTS corrente | installazioni on-prem che si aggiornano di rado |
| `:X.Y-lts` | l'ultima patch della linea LTS `X.Y` | restare su una linea LTS fino alla sua fine |
| `:sha-<commit>` | non si sposta mai | risalire da un'immagine al suo commit |

**stable**: un rilascio all'incirca ogni mese, da `master`. Le correzioni di
sicurezza vi arrivano con il rilascio successivo, o con una patch release
quando non possono aspettare (le scadenze sono in SECURITY.md). `:stable` e
`:latest` vanno solo avanti: una patch su una linea più vecchia non li fa mai
tornare indietro.

**lts**: ogni qualche rilascio `stable`, uno viene marcato come supporto a
lungo termine. La sua linea `X.Y` riceve allora **correzioni di sicurezza (e
di perdita di dati) per 12 mesi**, come patch release, e nient'altro. Pensato
per gli stabilimenti che qualificano un aggiornamento prima di installarlo e
non possono farlo ogni mese. `:lts` punta all'ultima linea LTS; una macchina
che deve restare su una linea usa `:X.Y-lts`.

Le edge box sono fissate alla versione del server che ha generato il loro
installer (`DRIVER_IMAGE_TAG`, dall'`OPENEDGE_VERSION` del server), così una
flotta non deriva quando `:latest` si sposta.

<a id="lts-lines"></a>

### Linee LTS

| Linea | Rilasciata | Correzioni di sicurezza fino al |
|---|---|---|
| — | | |

(Il primo rilascio LTS compila questa tabella. Una linea esce dalla tabella
quando i suoi 12 mesi sono finiti.)

<a id="cutting-a-release"></a>

## Preparare un rilascio

1. **CHANGELOG.** Rinominare `## [Unreleased]` in `## [X.Y.Z] - YYYY-MM-DD`
   (aggiungendo ` - LTS` per un rilascio LTS) e aggiungere sopra una nuova
   sezione vuota `## [Unreleased]`. Fare il commit tramite una pull request
   come per ogni modifica. Il workflow di rilascio pubblica quella sezione
   come note di rilascio, e avvisa quando manca. Una **pre-release**
   (`vX.Y.Z-rc.N`) non ha bisogno della propria sezione: senza, le note
   riportano `## [Unreleased]`. Note oltre i 110.000 caratteri vengono tagliate
   con un rimando al CHANGELOG (GitHub ne accetta al massimo 125.000).
2. **Master verde.** La CI sul commit da rilasciare deve essere verde, job di
   aggiornamento compreso (installa il rilascio precedente e lo aggiorna a
   questo, con i blocchi di un backup in corso e un log di audit lungo; una
   sola istruzione di migrazione fallita lo ferma: `test/upgrade/run.sh`). Il
   workflow di rilascio lo controlla: un tag su un commit che non è su `master`
   o su un branch `release/*`, o senza una CI verde, si ferma prima di
   compilare. Se la CI è ancora in corso, aspetta.
3. **Creare il tag, annotato:**

   ```bash
   git checkout master && git pull
   git tag -a v3.21.0 -m "OpenEdge 3.21.0"
   git push origin v3.21.0
   ```

   Per un rilascio **LTS**, e per ogni patch su una linea LTS, aggiungere una
   riga `Channel: lts` al messaggio del tag:

   ```bash
   git tag -a v3.24.0 -m "OpenEdge 3.24.0" -m "Channel: lts"
   ```

   Un backport su una linea LTS si tagga sul branch di quella linea
   (`release/3.24`), con la stessa riga `Channel: lts`.

4. **Il workflow fa il resto** (`.github/workflows/build.yml`, "Release"):
   compila ogni immagine per amd64 e arm64 con la versione incorporata,
   pubblica i tag dei canali, cerca vulnerabilità critiche nell'immagine
   (se ne trova una con una correzione disponibile non la firma), firma ogni immagine, vi allega SBOM e
   provenance, e crea la release GitHub con gli SBOM e un file di checksum
   firmato. Per rieseguirlo su un tag esistente: Actions → Release → Run
   workflow, indicando il tag.
5. **Compilare la tabella LTS** qui sopra se si trattava di un rilascio LTS.

Non spostare né cancellare un tag pubblicato. Un rilascio sbagliato si
corregge con la patch release successiva.

## Cosa contiene un rilascio

| Artefatto | Dove |
|---|---|
| Immagini di ogni servizio, `linux/amd64` + `linux/arm64` (`forecaster`: solo amd64) | `ghcr.io/inferis995/openedge-<service>:X.Y.Z` |
| Firma cosign keyless, per immagine | il registry, accanto all'immagine |
| SBOM CycloneDX per immagine (syft), come attestazione cosign firmata | il registry; e `sbom-image-<service>.cdx.json` sulla release GitHub |
| Provenance di build SLSA per immagine | il registry e le attestazioni GitHub |
| SBOM CycloneDX dei moduli Go | `openedge-X.Y.Z-go-modules.cdx.json` sulla release GitHub |
| SBOM CycloneDX dei pacchetti npm distribuiti al browser | `openedge-X.Y.Z-web-ui-npm.cdx.json` sulla release GitHub |
| Licenze dei moduli Go e dei pacchetti npm, con il loro testo | `THIRD_PARTY_NOTICES.txt` sulla release GitHub; nelle immagini: `/app/THIRD_PARTY_NOTICES.txt` in core-api (i moduli Go di tutti i servizi) e `/third-party-notices.txt` servito da web-ui (i pacchetti del bundle) |
| `SHA256SUMS` degli SBOM e delle licenze, e la sua firma keyless | `SHA256SUMS`, `SHA256SUMS.sigstore.json` sulla release GitHub |

<a id="verifying-a-release"></a>

## Verificare un rilascio

Ogni firma è **keyless**: non c'è alcuna chiave pubblica di OpenEdge da
distribuire. Il certificato di firma è emesso da Sigstore all'esecuzione di
GitHub Actions, e dice *quale workflow, in quale repository, su quale tag* ha
prodotto l'artefatto. Verificare significa controllare quell'identità:

```bash
IDENTITY='^https://github\.com/inferis995/openedge/\.github/workflows/build\.yml@refs/tags/v'
ISSUER=https://token.actions.githubusercontent.com
IMG=ghcr.io/inferis995/openedge-core-api:3.21.0
```

**La firma dell'immagine** ([cosign](https://docs.sigstore.dev/cosign/system_config/installation/) v3 o successivo: il workflow di rilascio firma con cosign 3):

```bash
cosign verify "$IMG" \
  --certificate-identity-regexp "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
```

**Lo SBOM allegato all'immagine**, verificato ed estratto:

```bash
cosign verify-attestation "$IMG" --type cyclonedx \
  --certificate-identity-regexp "$IDENTITY" --certificate-oidc-issuer "$ISSUER" \
  | jq -r '.payload' | base64 -d | jq '.predicate' > core-api.cdx.json
```

**La provenance di build** (GitHub CLI):

```bash
gh attestation verify "oci://$IMG" --repo inferis995/openedge
```

**I file sulla release GitHub:**

```bash
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
sha256sum -c SHA256SUMS
```

Fissare per digest ciò che si è verificato: `cosign verify` lo stampa, e
`image: ghcr.io/inferis995/openedge-core-api@sha256:…` in un file compose non
può cambiare a vostra insaputa.

<a id="verifying-images-on-an-edge-box"></a>

### Verificare le immagini su un edge box

driver-manager può rifiutare qualsiasi immagine che il workflow di rilascio
non abbia firmato: i driver che avvia e le immagini portate da un
aggiornamento OTA:

```bash
# nel .env dell'edge box
OPENEDGE_VERIFY_SIGNATURES=true
```

Prima di avviare un container esegue `cosign verify` (incluso nell'immagine di
driver-manager) sul **digest del registry** dell'immagine con l'identità
indicata sopra, e ricorda un digest già verificato. Un'immagine che non supera
la verifica non viene avviata: il gateway mostra
`ERR_DRIVER_IMAGE_SIGNATURE`, un aggiornamento OTA viene rifiutato e
registrato nel log.

| Variabile | Predefinito | |
|---|---|---|
| `OPENEDGE_VERIFY_SIGNATURES` | `false` | `true` attiva la verifica |
| `OPENEDGE_SIGNATURE_IDENTITY_REGEXP` | il `build.yml` di questo repository su un tag `v*` | un fork che pubblica le proprie immagini imposta la propria |
| `OPENEDGE_SIGNATURE_OIDC_ISSUER` | `https://token.actions.githubusercontent.com` | |
| `OPENEDGE_COSIGN_BIN` | `cosign` | |

È **disattivata per default**, per due motivi che valgono per molte
installazioni:

- un server compilato con `make start` esegue immagini che ha compilato da sé
  (`industrial-driver-*:latest`). Nessuno le ha firmate, e con la verifica
  attiva verrebbero tutte rifiutate;
- cosign verifica la firma rispetto ai servizi pubblici di Sigstore (la
  radice Fulcio e il transparency log Rekor). Una macchina senza accesso a
  internet non può verificare; questi siti verificano invece sulla macchina
  che importa le immagini, con i comandi indicati sopra.

## Aggiornamenti

`test/upgrade/run.sh` gira a ogni pull request (job di CI "Upgrade N-1 → N"):
installa il rilascio precedente (il tag `vX.Y.Z` più recente prima della
modifica) su un database vuoto, lo popola tramite le sue API e avvia la nuova
versione sullo stesso database. Fallisce quando un login, un'organizzazione,
un tag, il suo storico o le impostazioni dei moduli non si rileggono; quando
una tabella perde righe o sparisce una tabella o una colonna; quando un
riavvio modifica il database; o quando un'installazione nuova ha una colonna
che il database aggiornato non ha (una modifica arrivata solo in
`migrations/*.sql`, che non gira mai su un database esistente).

In locale, come root (Postgres gira come utente postgres):

```bash
make upgrade-test
sudo env "PATH=$PATH" UPGRADE_FROM=v3.18.0 test/upgrade/run.sh   # da un rilascio più vecchio
```

Una rimozione voluta si dichiara nella pull request che la introduce, con
`UPGRADE_ALLOW_DROP` / `UPGRADE_ALLOW_SHRINK` nel job di CI e una voce
`Changed (action may be needed)` nel CHANGELOG.

Aggiornare un'installazione: `make update` (`scripts/update-onprem.sh`): backup,
nuova versione, riavvio, controlli, e ritorno automatico alla versione di prima se
non funziona. Un server che compila dal codice segue il suo ramo, o l'ultimo tag se
sta su un tag; uno che usa le immagini pubblicate (`docker-compose.ghcr.yml`, con la
versione in `OPENEDGE_IMAGE_TAG`) passa all'ultimo rilascio, e se `cosign` è
installato ne verifica le firme. Le edge box tramite
OTA (`.claude/skills/openedge-ops/SKILL.md`, "Release, aggiornamenti e
verifica").
