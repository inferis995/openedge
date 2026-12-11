# L'app mobile (PWA)

OpenEdge sul telefono è la web UI stessa, installata nella schermata Home come
Progressive Web App: nessun app store, nessuna seconda base di codice, lo
stesso login, gli stessi permessi. Cosa aggiunge il telefono:

- **Un'app installabile** con la sua icona, una finestra a schermo intero e una
  home dedicata (`/m`): gli allarmi da riconoscere, i valori preferiti in tempo
  reale, le macchine preferite, i gateway.
- **Notifiche push degli allarmi**, per utente e per dispositivo, con la
  gravità minima e le ore di silenzio scelte dall'utente. Un tocco apre
  l'allarme.
- **Layout per telefono** delle pagine che servono a un operatore lontano
  dalla scrivania: accesso (MFA e SSO inclusi), elenco allarmi e pagina
  dell'allarme con riconoscimento e commento, preferiti, l'esploratore
  dell'impianto (`/uns`), stato dei gateway. Sotto i 768 px una barra in basso
  (Home, Allarmi, Preferiti, Impianto, Menu) sostituisce la barra laterale; il
  desktop è invariato.
- **Il guscio dell'app offline**: l'app si apre senza rete e segnala di essere
  offline. I dati non provengono mai da una cache (vedi
  [Cosa viene messo in cache](#cosa-viene-messo-in-cache)).

È una funzione di base: attiva per ogni organizzazione, nulla da abilitare.

## Installazione

Il server deve essere raggiunto in **HTTPS** con un certificato di cui il
telefono si fida (on-prem: `make onprem-tls` con la CA interna installata sui
telefoni, oppure un certificato proprio; cloud: Let's Encrypt). In semplice
http il browser mostra la pagina web ma non offre né l'installazione né le
push. `http://localhost` è l'unica eccezione, per lo sviluppo.

| Dispositivo | Come |
|---|---|
| **Android** (Chrome, Edge, Samsung Internet) | aprire l'indirizzo di OpenEdge, poi il menu del browser → **Installa app** (o *Aggiungi a schermata Home*). Chrome può proporlo con un banner. |
| **iPhone / iPad** (iOS/iPadOS 16.4 o successivo) | aprire l'indirizzo **in Safari**, toccare **Condividi** → **Aggiungi alla schermata Home** → **Aggiungi**. Aprire OpenEdge dalla nuova icona. |
| **Desktop** (Chrome, Edge) | l'icona di installazione nella barra degli indirizzi. Facoltativo: la web UI funziona come prima in una scheda. |

L'app parte su `/m`. Ogni pagina della web UI è raggiungibile da **Menu**.

## Attivare le notifiche

Su ogni dispositivo: **Profilo → Notifiche push → Attiva le notifiche**, poi
consentirle quando il telefono lo chiede. **Invia una prova** verifica
l'intera catena.

Requisiti, tutti necessari:

1. **HTTPS** (vedi sopra).
2. **`ENCRYPTION_KEY`** impostata su core-api (32 caratteri, la stessa chiave
   usata per gli altri segreti). Al primo avvio con la chiave, core-api genera
   la coppia di chiavi VAPID del server e la salva in `push_vapid` con la
   chiave privata cifrata. Senza la chiave le push sono spente e la pagina del
   profilo ne indica il motivo; nient'altro ne risente. Cambiare
   `ENCRYPTION_KEY` in seguito rende illeggibile la chiave salvata: le push si
   fermano con una riga di log esplicita finché non si rimette la vecchia
   chiave (o si cancella la riga di `push_vapid`, il che obbliga ogni
   dispositivo a iscriversi di nuovo).
3. **iPhone / iPad**: iOS/iPadOS **16.4 o successivo**, e l'app **aggiunta
   alla schermata Home** e aperta da lì: Safari in una scheda non può ricevere
   push. La pagina del profilo lo segnala quando è il caso.
4. Il telefono consente le notifiche per l'app (o per il browser), e il server
   raggiunge su internet i servizi push dei browser (HTTPS in uscita verso
   `fcm.googleapis.com`, `updates.push.services.mozilla.com`,
   `web.push.apple.com`, `*.push.apple.com`, `*.notify.windows.com`). Un
   server on-prem senza accesso a internet non può inviare push: è il servizio
   push del browser, non OpenEdge, a svegliare il telefono.

Facoltativi:

- `OPENEDGE_PUSH_SUBJECT`: chi i servizi push devono contattare per questo
  server (`mailto:ops@example.com` o un URL https). Predefinito:
  `OPENEDGE_PUBLIC_URL` se è https, altrimenti un indirizzo segnaposto.
  Impostarlo in produzione: Apple rifiuta i token il cui subject è un URL
  localhost.
- `OPENEDGE_PUSH_ALLOWED_ENDPOINTS`: prefissi di URL di endpoint aggiuntivi
  (separati da virgola, almeno `scheme://host/`) verso cui il server può
  inviare, per un servizio push self-hosted. Per impostazione predefinita sono
  accettati solo i servizi push dei browser elencati sopra: un endpoint è un
  URL che il browser consegna al server, e senza questa allow-list l'API delle
  iscrizioni potrebbe far chiamare al server qualsiasi indirizzo della rete di
  impianto.
- `notif_push_enabled=false` nelle impostazioni della piattaforma spegne il
  canale push per tutti.

## Quali allarmi arrivano a chi

Le push sono un canale della pipeline di notifica (`internal/notifications`),
accanto a email, Telegram, Slack, Teams e PagerDuty, e passano prima per gli
stessi filtri di piattaforma (gravità minima, notifica al rientro, limite di
frequenza, finestre di manutenzione, l'elenco dei canali di una regola). Poi,
per utente:

- **Organizzazione**: gli utenti dell'organizzazione dell'allarme e gli
  amministratori globali (che vedono ogni organizzazione). Un utente di
  un'altra organizzazione non lo riceve mai. Gli eventi di piattaforma (un
  gateway non raggiungibile, il database in difficoltà) vanno solo agli
  amministratori globali.
- **Preferenze** (Profilo → Notifiche push → *Quali allarmi*): attivo/spento,
  gravità minima (info, warning, critical), anche il rientro alla normalità,
  ore di silenzio nel fuso orario dell'utente con gli allarmi critici lasciati
  passare oppure no.
- **Dispositivi**: ogni dispositivo su cui l'utente le ha attivate (fino a
  20). Un dispositivo che accede come un altro utente passa a quell'utente.
  Un'iscrizione che il servizio push dichiara non più valida (HTTP 404/410:
  app disinstallata, permesso revocato) viene cancellata alla prima push che
  la trova in quello stato.

La notifica mostra gravità, tag e messaggio (`CRITICAL · reactor_temp`,
`Temperature exceeded limit (102.3 / 95)`); una push più recente sullo stesso
allarme sostituisce la precedente; una critica resta finché non viene vista.
Toccarla apre `/alarms/{id}`, dopo un nuovo accesso se la sessione è scaduta.

## Preferiti

Ogni utente tiene **tag** e **macchine** preferiti per organizzazione,
mostrati nella home mobile nel loro ordine: i tag con valore in tempo reale,
qualità ed età; le macchine con stato, allarmi aperti e da quando. I tag si
aggiungono in **Preferiti** (ricerca per nome o indirizzo), macchine e tag con
la **stella** nell'esploratore dell'impianto e in un allarme. Una macchina
rinominata o spostata resta tra i preferiti (è seguita tramite il suo asset);
una che scompare viene segnalata come tale.

## Sicurezza

- **Stessa autenticazione.** L'app è la web UI: lo stesso JWT, conservato
  dove lo conserva la web UI, gli stessi permessi e lo stesso perimetro di
  organizzazione su ogni chiamata API. Il service worker non vede mai un token.
- **Niente di privato in cache.** Il service worker mette in cache solo il
  guscio dell'app (HTML, script, stili, icone della release). Ogni richiesta a
  `/api`, `/oauth`, `/.well-known`, `/mqtt`, `/health`… va in rete senza
  modifiche, così come qualsiasi richiesta con un header `Authorization`.
  Offline, le pagine mostrano gli ultimi valori ricevuti e un banner segnala
  che l'app è offline.
- **Aggiornamenti.** Una nuova release viene installata in background e resta
  in attesa; l'app mostra *È pronta una nuova versione di OpenEdge. Ricarica*.
  La pagina non gira mai su un misto di due release, e un modulo in
  compilazione non viene perso per un aggiornamento.
- **L'uscita** può anche fermare le notifiche di questo dispositivo (Profilo
  → *Disattiva all'uscita*): l'iscrizione viene rimossa dal server mentre la
  sessione è ancora valida, poi dal browser.
- **La chiave privata VAPID** è cifrata con `ENCRYPTION_KEY` (AES-256-GCM),
  come gli altri segreti della piattaforma.
- **Content-Security-Policy.** `/sw.js` è servito con una propria CSP
  (`default-src 'self'`) e `Cache-Control: no-cache`, così un nuovo worker
  viene trovato alla visita successiva e il worker può raggiungere solo questa
  origine. Se si aggiunge una CSP all'intero sito nel reverse proxy, mantenere
  `worker-src 'self'` e `manifest-src 'self'` (o un `default-src 'self'` che
  li copra); il worker non usa script inline né `eval`.

## Cosa viene messo in cache

| Percorso | Service worker |
|---|---|
| Navigazioni di pagina (`/`, `/m`, `/alarms/42`…) | `index.html` della release installata, dalla cache |
| `/assets/*`, `/icons/*`, `/manifest.webmanifest`, `/avatar.png` | dalla cache (elencati in fase di build con un hash del contenuto) |
| `/api/*`, `/oauth/*`, `/.well-known/*`, `/mqtt`, `/health`, `/ready`, `/swagger`, `/metrics` | mai: solo rete |
| altre origini (tile delle mappe, font) | mai: la cache propria del browser |

## API

| Metodo | Percorso | Cosa |
|---|---|---|
| GET | `/api/push/config` | `{enabled, public_key, reason}` |
| GET | `/api/push/subscriptions` | i dispositivi del chiamante |
| POST | `/api/push/subscriptions` | `{endpoint, keys: {p256dh, auth}, device_name}` → 201 `{id}`; 400 per un endpoint che non è un servizio push, 409 oltre i 20 dispositivi, 503 quando le push sono spente |
| DELETE | `/api/push/subscriptions/:id` | rimuove uno dei dispositivi del chiamante |
| POST | `/api/push/unsubscribe` | `{endpoint}`: il dispositivo che esce |
| POST | `/api/push/test` | `{id?}`: una prova ai dispositivi del chiamante, indipendentemente dalle preferenze |
| GET / PUT | `/api/push/preferences` | `{enabled, min_severity, include_cleared, quiet_enabled, quiet_start, quiet_end, quiet_allow_critical, timezone}` |
| GET | `/api/favorites` | i preferiti del chiamante nell'organizzazione, con la posizione del tag o della macchina nel namespace |
| POST | `/api/favorites` | `{kind: "tag", tag_id}` oppure `{kind: "machine", path: "site/area/line/machine"}` |
| PUT | `/api/favorites/order` | `{ids: [...]}` |
| DELETE | `/api/favorites/:id` | |
| GET | `/api/alarms/:id` | un allarme con tag, gateway, area, sito e il commento di riconoscimento |
| POST | `/api/alarms/:id/ack` | ora accetta un `{comment}` facoltativo (al massimo 500 caratteri) |

Ogni percorso è limitato al chiamante: il dispositivo o il preferito di un
altro utente non viene trovato; il tag, la macchina o l'allarme di un'altra
organizzazione non viene trovato.

## Test

- Go: `internal/push` (gestione VAPID, iscrizioni, preferenze, payload,
  consegna verso un finto servizio push che verifica il token VAPID e decifra
  il payload con le chiavi dell'iscrizione; i test su database richiedono
  `OPENEDGE_TEST_DSN`), `internal/notifications` (il canale push).
- Web: vitest per le decisioni del service worker (`src/pwa/swCore.test.ts`),
  gli helper delle push, il riconoscimento nella pagina dell'allarme, la barra
  in basso.
- Accettazione (`test/acceptance/run.sh`, *Mobile app*): un servizio push
  sostitutivo (`test/acceptance/pushsink.py`, Python `cryptography` +
  `http_ece`, non la libreria del server) riceve l'allarme, verifica il token
  e lo decifra; 410 rimuove l'iscrizione; l'utente di un'altra organizzazione
  non riceve nulla; riconoscimento con commento; preferiti.
