# Single sign-on (OpenID Connect)

Gli utenti di un'organizzazione accedono a OpenEdge con l'account aziendale,
attraverso il provider di identità dell'azienda. Si usa lo standard
**OpenID Connect**, quindi funziona con qualsiasi provider conforme solo
configurandolo, senza codice: Keycloak, Microsoft Entra ID (Azure AD),
Google Workspace, Okta, Authentik, Auth0, ADFS, Zitadel e altri.

Ogni organizzazione ha il suo provider. La configurazione è in
**Impostazioni → Utenti → Accesso → Single sign-on** (amministratore
dell'organizzazione) oppure, per l'amministratore della piattaforma, in
**Sistema → SSO / OIDC** con l'organizzazione selezionata.

## Come funziona

1. Nella pagina di accesso l'utente sceglie **Accedi con SSO** e scrive
   l'e-mail aziendale (oppure il **codice organizzazione**).
2. OpenEdge trova l'organizzazione dal dominio dell'e-mail (i *domini
   ammessi* della configurazione) o dal codice, e manda il browser al
   provider.
3. L'utente si autentica nel provider (con la sua MFA, se il provider la
   chiede) e torna a OpenEdge.
4. OpenEdge verifica la risposta, trova o crea l'utente nell'organizzazione,
   ne aggiorna il ruolo dai gruppi e apre la sessione: lo stesso token di un
   accesso con password (`user_id`, `org_id`, `role`).

Dal punto di vista della sicurezza:

- **Authorization Code con PKCE** (S256), `state` legato al browser da un
  cookie HttpOnly e `nonce` nell'ID token: un codice intercettato o un
  accesso avviato da un altro browser non apre una sessione.
- **ID token verificato**: firma con le chiavi pubblicate dal provider
  (JWKS, tenute in memoria e scaricate di nuovo quando il provider ruota la
  chiave), `iss` uguale all'issuer configurato, `aud` (e `azp` quando ci
  sono più destinatari) uguale al client, scadenza, `nonce`.
- **Discovery** da `/.well-known/openid-configuration`, tenuta in memoria per
  un'ora; l'issuer del documento deve coincidere con quello configurato.
- Ogni connessione verso il provider (discovery, chiavi, token, userinfo)
  passa per la **politica delle connessioni in uscita** del server
  (`OPENEDGE_OUTBOUND_BLOCK_PRIVATE`, `OPENEDGE_OUTBOUND_ALLOW`, vedi
  `.env.example`): loopback e servizi metadati del cloud sono sempre
  rifiutati. Un Keycloak sulla LAN dello stabilimento funziona on-prem;
  su un server condiviso tra organizzazioni le reti private vanno ammesse
  esplicitamente.
- Il **client secret** è salvato cifrato con `ENCRYPTION_KEY` e non viene mai
  restituito dall'API (si vede solo se è impostato). Senza `ENCRYPTION_KEY`
  non può essere salvato. Un client pubblico (solo PKCE, senza secret) è
  ammesso.
- Il blocco dell'account vale anche per il single sign-on: un account
  bloccato resta bloccato.
- Ogni accesso e ogni rifiuto finiscono nel **registro di audit**
  (`login` con `method: sso`, oppure `sso_login` fallito con il motivo), così
  come le modifiche della configurazione (`sso_config_update`,
  `sso_config_delete`).

L'utente è collegato al provider con la coppia *(issuer, subject)*: se
l'e-mail cambia nel provider resta lo stesso utente. Al primo accesso un
utente che esiste già con la stessa e-mail nell'organizzazione viene
collegato, non duplicato. Un amministratore della piattaforma (senza
organizzazione) non è mai raggiungibile dal provider di un'organizzazione.

## La configurazione

| Campo | Cosa fa |
|---|---|
| Attivo | Spento, nessuno accede con il provider e le password tornano a funzionare |
| Redirect URI | Da registrare nel provider: `https://<host>/api/auth/sso/oidc/callback` |
| URL dell'issuer | L'indirizzo del provider, senza `/.well-known/...`, esattamente come nel campo `issuer` della sua discovery (barra finale compresa: Auth0 e Authentik la hanno, Keycloak ed Entra no) |
| Client ID / secret | Dell'applicazione registrata nel provider; il secret è facoltativo per un client pubblico |
| Scope | `openid email profile` di base; aggiungere `groups` dove il provider lo richiede (Okta) |
| Domini e-mail ammessi | Solo questi domini possono accedere; indirizzano anche l'accesso per e-mail a questa organizzazione. Un dominio appartiene a una sola organizzazione, e un amministratore di organizzazione non può indicarne uno in cui hanno l'indirizzo utenti di un'altra organizzazione (lo può fare l'amministratore della piattaforma) |
| Codice organizzazione | Facoltativo: l'utente può scriverlo al posto dell'e-mail |
| Claim | Dove leggere e-mail, nome, nome utente e gruppi; i gruppi accettano un percorso con i punti (`realm_access.roles`) |
| Gruppi e ruoli | Un gruppo del provider → un ruolo di OpenEdge (amministratore dell'organizzazione, valutatore, utente) |
| Ruolo di chi non è in nessun gruppo | Un ruolo, oppure *rifiuta l'accesso* |
| Crea gli utenti al primo accesso | Spento, accedono solo gli utenti che esistono già (stessa e-mail) |
| Richiedi un'e-mail verificata | Rifiuta un token senza `email_verified: true`; un `false` esplicito è sempre rifiutato |
| Solo single sign-on | Gli utenti dell'organizzazione non possono accedere con la password |

Il pulsante **Prova il provider** scarica la discovery e mostra gli endpoint:
un issuer sbagliato si vede prima che lo veda un utente.

**Ruoli dai gruppi.** Con almeno una mappatura, il ruolo segue i gruppi del
provider a **ogni accesso**: chi esce dal gruppo degli amministratori torna
utente al successivo accesso, e le sue sessioni aperte come amministratore
vengono chiuse. Se l'utente è in più gruppi mappati vince il ruolo più alto.
Senza mappature il ruolo è quello predefinito alla creazione e poi si
gestisce in OpenEdge. I permessi granulari (scrittura tag, esportazioni...)
restano gestiti in OpenEdge.

**Solo single sign-on e accesso d'emergenza.** Con *Solo single sign-on*
il login con password degli utenti dell'organizzazione risponde «la tua
organizzazione accede con il single sign-on» (solo a password corretta: una
password sbagliata non dice nulla e non conta per il blocco dell'account,
così nessuno può bloccare un utente SSO a forza di tentativi). Gli
**amministratori della piattaforma** accedono sempre con password e MFA: sono
la via d'uscita se il provider è irraggiungibile o configurato male. Basta
spegnere *Attivo* per ridare le password all'organizzazione. Vale anche per
il consenso OAuth dei client MCP, che usa il login con password.

**MFA.** Con il single sign-on la verifica in due passaggi è compito del
provider di identità: configurarla lì. L'obbligo MFA dell'organizzazione
(`mfa_required`) riguarda gli accessi con password.

**Disconnessione.** Uscendo da OpenEdge una sessione aperta con il single
sign-on esce anche dal provider, se questo pubblica un
`end_session_endpoint` (RP-initiated logout, con `client_id` e
`post_logout_redirect_uri` = `https://<host>/login`, da registrare nel
provider tra gli URI di logout ammessi).

**URL pubblico.** Il redirect URI si costruisce da `OPENEDGE_PUBLIC_URL`,
altrimenti da `PUBLIC_HOST` (in https), altrimenti dall'indirizzo con cui il
browser ha raggiunto OpenEdge.

## Keycloak

1. **Realm.** In Keycloak crea (o scegli) un realm, ad esempio `openedge`.
   L'issuer è `https://<keycloak>/realms/openedge`.
2. **Client.** *Clients → Create client*: tipo *OpenID Connect*, Client ID
   `openedge`. In *Capability config* attiva *Client authentication*
   (client confidenziale) e lascia solo *Standard flow*. In *Login settings*:
   - *Valid redirect URIs*: il redirect URI mostrato da OpenEdge
     (`https://<host>/api/auth/sso/oidc/callback`);
   - *Valid post logout redirect URIs*: `https://<host>/login`;
   - *Web origins*: `https://<host>`.
   In *Advanced → Proof Key for Code Exchange* scegli `S256`.
3. **Secret.** *Clients → openedge → Credentials*: copia il *Client secret*
   in OpenEdge.
4. **Gruppi.** *Groups*: crea ad esempio `oe-admins` e `oe-users` e assegna gli
   utenti. Poi *Client scopes → openedge-dedicated → Add mapper → By
   configuration → Group Membership*: nome `groups`, *Token Claim Name*
   `groups`, *Full group path* spento (OpenEdge accetta anche `/oe-admins`),
   *Add to ID token* acceso.
   In alternativa ai gruppi si possono usare i ruoli di realm: claim gruppi
   `realm_access.roles` (sono nel token per impostazione predefinita).
5. **E-mail verificata.** Keycloak mette `email_verified: false` agli utenti
   creati a mano senza verifica: segna *Email verified* sugli utenti (o
   importali da LDAP/AD, dove lo è), altrimenti l'accesso viene rifiutato.
6. **In OpenEdge:** *Parti da → Keycloak*, issuer, client ID, secret, domini
   ammessi, claim gruppi `groups`, mappature `oe-admins → Amministratore
   dell'organizzazione`, `oe-users → Utente`. *Prova il provider*, *Salva*.

Per una prova in locale con Keycloak in Docker su `http://...` imposta
`OPENEDGE_SSO_ALLOW_HTTP_ISSUER=true` su core-api (mai in produzione).
L'issuer deve essere lo stesso indirizzo per il browser e per core-api
(in Keycloak: `KC_HOSTNAME`); un indirizzo di loopback va ammesso con
`OPENEDGE_OUTBOUND_ALLOW`.

## Microsoft Entra ID (Azure AD)

1. **Registrazione dell'app.** Portale Azure → *Microsoft Entra ID → App
   registrations → New registration*: nome `OpenEdge`, *Accounts in this
   organizational directory only* (single tenant), *Redirect URI* di tipo
   **Web** con il redirect URI di OpenEdge.
2. **Secret.** *Certificates & secrets → New client secret*: copia il
   *Value* (non l'ID) in OpenEdge. Annota la scadenza: va rinnovato.
3. **Issuer.** `https://login.microsoftonline.com/<Directory (tenant) ID>/v2.0`.
   Usare sempre il tenant: `common` e `organizations` accettano account di
   qualsiasi tenant e non possono essere verificati contro un issuer solo.
4. **Gruppi.** *Token configuration → Add groups claim*: *Security groups*
   (o *Groups assigned to the application*), nel token ID. Entra mette nel
   claim gli **Object ID** dei gruppi, non i nomi: nelle mappature di OpenEdge
   scrivi l'Object ID (ad es. `3f2a...-...`). Con molti gruppi per utente
   (oltre 200) Entra non li mette nel token: assegna i gruppi
   all'applicazione e scegli *Groups assigned to the application*.
   In alternativa usa gli *App roles* dell'applicazione e il claim `roles`.
5. **E-mail.** Entra non manda `email_verified`: in OpenEdge spegni
   *Richiedi un'e-mail verificata* (il tenant è fissato dall'issuer). Se il
   claim `email` è vuoto per alcuni utenti, aggiungi il claim facoltativo
   `email` in *Token configuration* oppure usa `preferred_username` come
   claim e-mail.
6. **Logout.** In *Authentication* aggiungi `https://<host>/login` come
   *Front-channel logout URL*.
7. **In OpenEdge:** *Parti da → Microsoft Entra ID*, issuer con il tenant,
   client ID (*Application (client) ID*), secret, domini ammessi, claim gruppi
   `groups`, mappature con gli Object ID.

## Google Workspace

1. Google Cloud Console → *APIs & Services → OAuth consent screen*: tipo
   **Internal** (solo gli utenti del tuo Workspace).
2. *Credentials → Create credentials → OAuth client ID*: tipo *Web
   application*, *Authorized redirect URIs* con il redirect URI di OpenEdge.
   Copia client ID e secret.
3. **In OpenEdge:** *Parti da → Google Workspace*, issuer
   `https://accounts.google.com`, client ID, secret e **domini ammessi
   obbligatori** (il dominio del Workspace): l'issuer di Google è lo stesso
   per tutti gli account Google del mondo, senza domini chiunque potrebbe
   entrare. Google non manda i gruppi nel token: niente mappature, ruolo
   predefinito *Utente*; i ruoli si gestiscono in OpenEdge.

## Okta, Authentik, Auth0

- **Okta:** app *OIDC – Web Application*, *Sign-in redirect URI* di
  OpenEdge. Issuer `https://<org>.okta.com` (o l'authorization server
  `https://<org>.okta.com/oauth2/default`). Per i gruppi: nell'app, *Sign On →
  Groups claim filter* `groups` *Matches regex* `.*`, e aggiungi lo scope
  `groups`.
- **Authentik:** *Providers → OAuth2/OpenID Provider*, client confidenziale,
  redirect URI di OpenEdge. Issuer
  `https://<authentik>/application/o/<slug-applicazione>/`, con la barra
  finale. Claim gruppi `groups`.
- **Auth0:** *Applications → Regular Web Application*, *Allowed Callback
  URLs* con il redirect URI. Issuer `https://<tenant>.auth0.com/` (con la
  barra, come nel documento). I gruppi o ruoli si aggiungono con una *Action*
  in un claim con namespace, ad es. `https://openedge/roles`: è un nome di
  claim valido come percorso dei gruppi.

## Accesso

- Dalla pagina di accesso: **Accedi con SSO**, poi e-mail aziendale o codice
  organizzazione.
- Un link diretto, ad esempio per un'icona nel portale aziendale:
  `https://<host>/api/auth/sso/oidc/login?org=<codice>` oppure
  `?email=<indirizzo>`.

Se l'accesso è rifiutato la pagina di accesso dice perché: dominio non
ammesso, e-mail non verificata, nessun gruppo autorizzato, utente non
presente (creazione automatica spenta), account bloccato, provider
irraggiungibile. Il dettaglio tecnico (ad es. l'audience sbagliata) è nel
registro di audit e nei log di core-api.

## API e CLI

| Metodo | Percorso | |
|---|---|---|
| GET | `/api/organizations/:id/sso` | Configurazione (senza secret), redirect URI, se `ENCRYPTION_KEY` è impostata |
| PUT | `/api/organizations/:id/sso` | Salva; `client_secret` vuoto mantiene quello salvato |
| DELETE | `/api/organizations/:id/sso` | Rimuove; gli utenti restano |
| POST | `/api/organizations/:id/sso/test` | Scarica la discovery dell'issuer nel corpo |
| GET | `/api/auth/sso/:nome/login` | Inizio dell'accesso (`email`, `org` o `org_id`) |
| GET | `/api/auth/sso/:nome/callback` | Ritorno dal provider |
| GET | `/api/auth/sso-logout` | URL di logout del provider per la sessione corrente |

Solo l'amministratore dell'organizzazione (o della piattaforma). Dalla CLI:

```bash
openedge api GET /api/organizations/3/sso
openedge api PUT /api/organizations/3/sso '{"enabled":true,"issuer_url":"https://idp.acme.it/realms/openedge","client_id":"openedge","client_secret":"...","allowed_domains":["acme.it"],"groups_claim":"groups","role_mappings":[{"group":"oe-admins","role":"admin"}],"default_role":"user","auto_provision":true,"require_verified_email":true,"sso_required":false}'
```

Il secret si scrive e non si legge mai.

## Dalla configurazione Google / Azure AD precedente

Le configurazioni create con le versioni precedenti (provider `google` o
`azure`) vengono convertite una volta all'avvio in configurazioni OpenID
Connect, con lo stesso redirect URI (`/api/auth/sso/google/callback` o
`/azure/callback`), quindi nel provider non cambia nulla:

- Google diventa l'issuer `https://accounts.google.com` con il dominio
  indicato come dominio ammesso; senza dominio la creazione automatica degli
  utenti viene spenta (accedono solo gli utenti esistenti) finché non si
  impostano i domini.
- Azure AD con il tenant diventa `https://login.microsoftonline.com/<tenant>/v2.0`.
  Senza tenant (`common`, qualsiasi tenant) non è verificabile: la
  configurazione viene convertita **spenta**, da completare con l'issuer del
  tenant.
- Il secret viene cifrato con `ENCRYPTION_KEY` (se impostata).

I vecchi endpoint `/api/organizations/:id/sso-providers` non esistono più.
