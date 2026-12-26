# Ruoli e onboarding

```
Amministratore globale (role=admin, org_id=NULL)
 ├── Vede e gestisce TUTTE le organizzazioni
 ├── Crea ed elimina le organizzazioni
 ├── Accede alle impostazioni di sistema, al log di audit, a backup e ripristino
 └── Non può essere limitato a una sola organizzazione

Amministratore di organizzazione (role=admin, org_id=N)
 ├── Vede SOLO la propria organizzazione (isolata)
 ├── Invita e gestisce gli utenti della propria organizzazione
 ├── Configura gateway, tag, allarmi, ricette, turni
 ├── Scarica lo ZIP dell'installer edge
 ├── Gestisce i webhook
 └── Non accede ad altre organizzazioni né alle impostazioni di sistema

Utente di organizzazione (role=user, org_id=N)
 ├── Sola lettura: dashboard, trend, allarmi, KPI, OEE
 ├── Può confermare gli allarmi
 └── Non può creare, modificare o eliminare alcuna configurazione

Valutatore (role=assessor, org_id=N o NULL)
 ├── Esegue gli assessment di sicurezza OT nella propria organizzazione e in quelle assegnate
 ├── Raggiunge un'organizzazione assegnata solo tramite le route degli assessment
 ├── Raggiunge i suoi incidenti solo come membro del team incidenti (docs/modules/NIS2_INCIDENTS.md)
 └── Altrove è un Utente di organizzazione (docs/modules/ASSESSMENT.md)
```

## Account limitati ad alcuni siti o aree

Un utente o un amministratore di organizzazione può essere limitato ad alcuni
**siti**, ad alcune **aree** o a entrambi (allora vale solo l'incrocio: le aree
scelte che stanno nei siti scelti). Si imposta in *Impostazioni › Utenti*,
oppure con:

```bash
openedge users create --org 2 --username linea1 --password '<almeno 12 caratteri>' --area 3
openedge users limit linea1 --site 1 --site 2     # sostituisce i limiti di prima
openedge users limit linea1 --all                 # toglie i limiti
```

Il limite lo applica il server a ogni richiesta, qualunque sia la strada: pagine,
app, API, i3X, CLI e agenti MCP che lavorano con quell'account.

| | Account limitato |
|---|---|
| **Vede e comanda** | gateway, tag (anche i fogli da importare ed esportare), valori dal vivo e storici, trend, allarmi, sinottici, ricette, sequenze, OEE, previsioni, contatori, risorse prenotate, HACCP dei suoi siti e delle sue aree. Le notifiche sul telefono arrivano solo per i suoi allarmi |
| **Vede in parte** | un sinottico o una ricetta che tocca anche altre aree si apre senza quella parte e non si può modificare né eseguire |
| **Vede come tutti** | i documenti dell'organizzazione: ordini di produzione, pianificazione, fermi, manutenzione, qualità, ore, turni, registri NIS2 e inventario OT. Possono nominare macchine di altre aree |
| **Non ha** | ciò che riguarda l'organizzazione intera: utenti, registro delle attività, rapporti, regole, tag calcolati, inventario, impostazioni, collegamento MQTT del browser. Risponde `403` con `"code": "plant_scope"` e la pagina lo dice |

- **Cambiare i limiti ha effetto subito** sulle richieste, ed entro 30 secondi
  sui valori dal vivo delle pagine già aperte.
- **Un sito o un'area non si elimina finché qualcuno vede solo quello**: senza,
  il suo account resterebbe senza limiti. La risposta (`409`) dice di chi si
  tratta.
- L'amministratore globale non può essere limitato.
- La separazione tra **organizzazioni** resta un'altra cosa, e più forte: per
  clienti diversi si usano organizzazioni diverse, non aree della stessa.

## Cosa può fare l'amministratore di organizzazione senza chiamarvi

Tutto dal pannello **Infrastruttura** (icona del server nella barra laterale):
- Invitare utenti via e-mail: ricevono un link e creano il proprio account
- Scaricare lo ZIP dell'installer edge già configurato (nessuna modifica manuale di `.env`)
- Aggiungere, modificare ed eliminare gateway e tag
- Configurare le soglie di allarme per tag
- Creare ricette (insiemi di setpoint con un nome)
- Gestire i webhook per le integrazioni esterne
- Vedere in tempo reale lo stato online/offline degli edge

## Flusso di onboarding dei clienti

Tutto è automatico: nessun lavoro manuale per cliente dopo la configurazione
iniziale.

```mermaid
flowchart TD
    A[L'amministratore globale crea l'organizzazione nella UI] --> B["La piattaforma predispone:<br/>utente Mosquitto DynSec org-{id} con ACL su uns/{org_id}/#<br/>credenziali MQTT dell'organizzazione salvate nel database"]
    B --> C["L'amministratore di organizzazione invita gli utenti<br/>(Utenti → Inviti → e-mail)"]
    C --> D["L'utente riceve un link monouso<br/>(/accept-invite?token=…)"]
    D --> E[L'utente imposta una password e accede: vede solo la sua organizzazione]
```

**Configurazione del dispositivo edge** (anche qui nessuna configurazione
manuale per il cliente):
1. L'amministratore di organizzazione scarica l'installer edge
2. Ottiene uno ZIP con `docker-compose.yml` + `.env` già compilato con le sue credenziali MQTT
3. Esegue `docker compose up -d` sul suo PC industriale
4. Entro 30 secondi l'edge compare come "Online" nella sua dashboard
