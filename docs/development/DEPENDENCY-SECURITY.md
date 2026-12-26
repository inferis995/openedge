# Tenere aggiornate le dipendenze

Cinque strati di questa piattaforma includono codice di terze parti, e
ciascuno invecchia in modo diverso. Qualcosa di automatico deve sorvegliarli
tutti e cinque, perché il guasto tipico non è una build rotta: è una build
che resta verde mentre il codice sottostante invecchia.

| Strato | Manifesto | Sorvegliato da |
|---|---|---|
| Moduli Go + stdlib | `go.mod` / `go.sum` | controllo `govulncheck` |
| Pacchetti del frontend | `services/web-ui/package.json` | controllo `npm audit` |
| Userland dei container (Alpine, nginx) | righe `FROM` nei Dockerfile | Trivy |
| Immagini di terzi (database, broker, cache, proxy, monitoraggio) | righe `image:` nei file compose e nell'installer edge | Trivy, ogni notte; Dependabot per i file compose |
| GitHub Actions | `.github/workflows/*`, `.github/actions/*` | Dependabot; ogni azione è bloccata a un commit |

A ogni pull request la CI esegue anche Trivy sui lockfile (Python compreso) e
sulle immagini di core-api e web-ui: una CRITICAL con correzione disponibile
fa fallire la pull request, tutto da MEDIUM in su viene stampato per il
revisore (job "Vulnerability Scan"). Ogni rilascio pubblica gli SBOM
CycloneDX di ciò che pubblichiamo, così un cliente può eseguire lo
stesso controllo su ciò che ha installato (docs/development/RELEASES.md).

La stessa CI controlla le **licenze** (`go run ./scripts/notices -npm
services/web-ui -check`, job "Go Vulnerability Scan"): sono accettate quelle
che chiedono solo di riportare il loro testo (MIT, BSD, Apache-2.0, ISC, …) e
MPL-2.0 / EPL-2.0. Una dipendenza GPL, AGPL, SSPL, o senza licenza, fa fallire
la pull request: o si sostituisce, o si aggiunge la sua licenza all'elenco in
`scripts/notices/main.go` spiegando perché. I testi escono con ogni rilascio
(`THIRD_PARTY_NOTICES.txt`).

Lo strato dei container è quello che sorprende: una CVE di OpenSSL
nell'immagine di runtime non compare in nessun manifesto, quindi un progetto
può essere verde sia su `go.sum` sia su `package-lock.json` e distribuire
comunque uno userland vulnerabile.

## Le due metà

**Dependabot apre le PR** (`.github/dependabot.yml`), ogni settimana, il
lunedì mattina. Gli aggiornamenti patch e minor sono raggruppati in una PR per
ecosistema; le major arrivano da sole, perché sono quelle su cui qualcuno
deve ragionare. Niente viene unito da solo: un aggiornamento di dipendenza qui
arriva negli stabilimenti industriali, quindi lo approva una persona. Ciò che
l'automazione garantisce è che l'aggiornamento sia sempre proposto e mai perso
in silenzio.

**I controlli decidono se una versione è accettabile**, a ogni PR (in `CI`)
e di nuovo ogni notte sul codice invariato (in `Security`). L'esecuzione
notturna non è ridondante: la maggior parte delle vulnerabilità arriva senza
che nessuno faccia push. Un advisory pubblicato stamattina su una dipendenza
ferma da sei mesi è invisibile a ogni controllo avviato dal push, perché non
c'è nessun push.

Se la scansione notturna fallisce, apre una issue con l'etichetta
`security-scan` e l'elenco dei job falliti. La commenta solo quando
quell'elenco cambia, e la chiude da sola la notte in cui la scansione torna
verde: le date di apertura e chiusura dicono in quanto tempo si corregge, che è
l'impegno di `SECURITY.md`. Chiuderla a mano senza correggere la causa ne apre
una nuova la notte dopo.

## Il codice nostro

- **CodeQL** (`.github/workflows/codeql.yml`) analizza Go, TypeScript, Python e
  i workflow a ogni pull request verso `master` e ogni lunedì. I risultati sono
  in Security → Code scanning. Un risultato si corregge, oppure si chiude lì con
  una motivazione scritta: è la traccia che un valutatore IEC 62443-4-1 o CRA
  chiede.
- **gosec** gira in `golangci-lint` sulle righe che una modifica aggiunge.
- **gitleaks** (job "Secret Scan") ferma una password o una chiave scritta nel
  repository, che è pubblico. Un risultato vero si tratta come una credenziale
  rubata: prima si revoca, poi si toglie. Le eccezioni sono in `.gitleaks.toml`,
  ciascuna con il motivo.

## Quando un controllo fallisce

**Go**: `scripts/govulncheck-gate.sh`. Fallisce solo sugli advisory
raggiungibili tramite chiamate: una funzione vulnerabile che questo codice non
invoca mai è rumore, e un controllo pieno di rumore è un controllo che la
gente silenzia. Si corregge aggiornando. Se non esiste una versione corretta
in nessun rilascio *e* il percorso vulnerabile è davvero irraggiungibile,
aggiungere l'ID ad `ACCEPTED` con la motivazione: le voci esistenti sul daemon
Moby mostrano la forma di una giustificazione accettabile.

**Frontend**: `scripts/npm-audit-gate.sh`. Diviso in base a dove gira il
codice:

- Le dipendenze di *produzione* arrivano nel browser e sono raggiungibili da
  chiunque possa caricare la UI. Qualsiasi advisory fa fallire, a qualsiasi
  gravità, senza allowlist.
- Le dipendenze di *sviluppo* non escono mai dalla CI o da un portatile,
  quindi un path traversal nel dev server non è un'esposizione per i clienti.
  Fanno fallire da high/critical in su, che è anche dove si annida la
  compromissione della supply chain in fase di build, e possono essere
  accettate con una motivazione scritta.

Di solito `npm audit fix` dentro `services/web-ui` è l'intera correzione,
perché gli intervalli semver dichiarati ammettono già la versione corretta e
solo il lockfile è vecchio.

**Immagini di terzi**: aggiornare il tag nei file compose, e in
`internal/handlers/edge_installer.go` se l'immagine gira anche sugli edge box.
Le HIGH vengono stampate, le CRITICAL fanno fallire: sono immagini che solo i
loro manutentori possono ricompilare.

**Immagini di base**: aggiornare il tag `FROM`. La scansione gira con
`--ignore-unfixed`, quindi tutto ciò che segnala ha un tag corretto
disponibile; c'è sempre qualcosa da fare. L'elenco delle immagini viene letto
dai Dockerfile al momento della scansione invece di essere elencato nel
workflow, così non può divergere da ciò che viene davvero compilato.

## Tenere coerente la toolchain

`GO_VERSION` nei workflow di CI deve coincidere con la toolchain in `go.mod`,
e il tag `golang:` in ogni Dockerfile deve coincidere con entrambi. Non è
ordine fine a se stesso: `govulncheck` segnala in base alla versione di Go che
lo esegue, quindi se la CI scansiona con 1.25 mentre un Dockerfile compila con
1.24, quel servizio esce con gli advisory della stdlib che la 1.25 corregge e
la scansione risulta pulita. Lo stesso vale per il tag `alpine:` di runtime,
ed è per questo che sono tutti fissati su un'unica versione.
