# Tenere aggiornate le dipendenze

Quattro strati di questa piattaforma includono codice di terze parti, e
ciascuno invecchia in modo diverso. Qualcosa di automatico deve sorvegliarli
tutti e quattro, perché il guasto tipico non è una build rotta: è una build
che resta verde mentre il codice sottostante invecchia.

| Strato | Manifesto | Sorvegliato da |
|---|---|---|
| Moduli Go + stdlib | `go.mod` / `go.sum` | controllo `govulncheck` |
| Pacchetti del frontend | `services/web-ui/package.json` | controllo `npm audit` |
| Userland dei container (Alpine, nginx) | righe `FROM` nei Dockerfile | Trivy |
| GitHub Actions | `.github/workflows/*` | Dependabot |

A ogni pull request la CI esegue anche Trivy sui lockfile (Python compreso) e
sulle immagini di core-api e web-ui: una CRITICAL con correzione disponibile
fa fallire la pull request, tutto da MEDIUM in su viene stampato per il
revisore (job "Vulnerability Scan"). Ogni rilascio pubblica gli SBOM
CycloneDX di tutti e quattro gli strati, così un cliente può eseguire lo
stesso controllo su ciò che ha installato (docs/development/RELEASES.md).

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

Se la scansione notturna fallisce, apre una issue di tracciamento con
l'etichetta `security-scan` e la commenta ogni notte successiva invece di
crearne un duplicato. Chiuderla senza correggere la causa significa solo che
si riapre.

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
