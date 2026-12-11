# The mobile app (PWA)

OpenEdge on a phone is the web UI itself, installed on the home screen as a
Progressive Web App: no app store, no second codebase, the same login, the
same permissions. What a phone adds:

- **An installable app** with its own icon, a full-screen window and a home of
  its own (`/m`): alarms to acknowledge, the favorite values live, the favorite
  machines, the gateways.
- **Push notifications of alarms**, per user and per device, with the user's
  own lowest severity and quiet hours. A tap opens the alarm.
- **Phone layouts** of the pages an operator needs away from the desk: sign-in
  (MFA and SSO included), alarm list and alarm page with acknowledgement and
  comment, favorites, the plant explorer (`/uns`), gateway status. A bottom
  bar (Home, Alarms, Favorites, Plant, Menu) replaces the sidebar under 768 px;
  the desktop is unchanged.
- **The app shell offline**: the app opens without network and says it is
  offline. Data never comes from a cache (see [What is cached](#what-is-cached)).

It is a core feature: on for every organization, nothing to enable.

## Install it

The server must be reached over **HTTPS** with a certificate the phone trusts
(on-prem: `make onprem-tls` with the internal CA installed on the phones, or
your own certificate; cloud: Let's Encrypt). Over plain http the browser shows
the web page but offers neither installation nor push. `http://localhost` is
the only exception, for development.

| Device | How |
|---|---|
| **Android** (Chrome, Edge, Samsung Internet) | open the OpenEdge address, then the browser menu → **Install app** (or *Add to Home screen*). Chrome may offer it in a banner. |
| **iPhone / iPad** (iOS/iPadOS 16.4 or later) | open the address **in Safari**, tap **Share** → **Add to Home Screen** → **Add**. Open OpenEdge from the new icon. |
| **Desktop** (Chrome, Edge) | the install icon in the address bar. Optional: the web UI works as before in a tab. |

The app starts on `/m`. Every page of the web UI is reachable from **Menu**.

## Turn on notifications

On each device: **Profile → Push notifications → Turn on notifications**, then
allow them when the phone asks. **Send a test** checks the whole chain.

Requirements, all of them:

1. **HTTPS** (above).
2. **`ENCRYPTION_KEY`** set on core-api (32 characters, the same key used for
   the other secrets). At the first start with the key, core-api generates the
   server's VAPID key pair and stores it in `push_vapid` with the private key
   encrypted. Without the key, push is off and the profile page says why;
   nothing else is affected. Changing `ENCRYPTION_KEY` later makes the stored
   key unreadable: push stops with a clear log line until the old key is put
   back (or the `push_vapid` row is deleted, which makes every device
   subscribe again).
3. **iPhone / iPad**: iOS/iPadOS **16.4 or later**, and the app **added to the
   home screen** and opened from there — Safari in a tab cannot receive push.
   The profile page says so when it is the case.
4. The phone allows notifications for the app (or for the browser), and the
   server reaches the push services of the browsers on the internet (outbound
   HTTPS to `fcm.googleapis.com`, `updates.push.services.mozilla.com`,
   `web.push.apple.com`, `*.push.apple.com`, `*.notify.windows.com`). An
   on-prem server without internet access cannot send push: it is the
   browser's push service, not OpenEdge, that wakes the phone.

Optional:

- `OPENEDGE_PUSH_SUBJECT` — who the push services contact about this server
  (`mailto:ops@example.com` or an https URL). Default: `OPENEDGE_PUBLIC_URL`
  when it is https, else a placeholder address. Set it in production: Apple
  refuses tokens whose subject is a localhost URL.
- `OPENEDGE_PUSH_ALLOWED_ENDPOINTS` — extra endpoint URL prefixes
  (comma-separated, `scheme://host/` at least) the server may send to, for a
  self-hosted push service. By default only the browsers' push services above
  are accepted: an endpoint is a URL the browser hands the server, and without
  this allow-list the subscription API could make the server call any address
  of the plant network.
- `notif_push_enabled=false` in the platform settings turns the push channel
  off for everybody.

## Which alarms reach whom

Push is a channel of the notification pipeline (`internal/notifications`),
next to email, Telegram, Slack, Teams and PagerDuty, and goes through the
same platform filters first (minimum severity, notify on cleared, rate limit,
maintenance windows, a rule's own channel list). Then, per user:

- **Organization**: the users of the alarm's organization, and the global
  administrators (who see every organization). A user of another organization
  never receives it. Platform events (a gateway down, the database in trouble)
  go to global administrators only.
- **Preferences** (Profile → Push notifications → *Which alarms*): on/off,
  lowest severity (info, warning, critical), also the return to normal, quiet
  hours in the user's time zone with critical alarms let through or not.
- **Devices**: every device the user turned on (up to 20). A device that signs
  in as another user moves to that user. A subscription the push service
  declares gone (HTTP 404/410: app uninstalled, permission revoked) is deleted
  at the first push that finds it so.

The notification shows severity, tag and message (`CRITICAL · reactor_temp`,
`Temperature exceeded limit (102.3 / 95)`); a newer push about the same alarm
replaces the older one; a critical one stays until seen. Tapping it opens
`/alarms/{id}` — after signing in again if the session expired.

## Favorites

Each user keeps favorite **tags** and **machines** per organization, shown on
the mobile home in their order: tags with their live value, quality and age;
machines with their state, open alarms and since when. Add tags on
**Favorites** (search by name or address), machines and tags with the **star**
in the plant explorer and on an alarm. A machine that is renamed or moved stays
a favorite (it is followed by its asset); one that disappears is marked so.

## Security

- **Same authentication.** The app is the web UI: the same JWT, kept where the
  web UI keeps it, the same permissions and organization scoping on every API
  call. The service worker never sees a token.
- **Nothing private in a cache.** The service worker caches the app shell only
  (HTML, scripts, styles, icons of the release). Every request to `/api`,
  `/oauth`, `/.well-known`, `/mqtt`, `/health`… goes to the network untouched,
  and so does any request carrying an `Authorization` header. Offline, pages
  show the last values they received and a banner says the app is offline.
- **Updates.** A new release is installed in the background and waits; the
  app shows *A new version is ready — Reload*. The page never runs on a mix of
  two releases, and a form being filled in is not lost to an update.
- **Signing out** can also stop this device's notifications (Profile → *Turn
  off on sign out*): the subscription is removed from the server while the
  session is still valid, then from the browser.
- **The VAPID private key** is encrypted with `ENCRYPTION_KEY` (AES-256-GCM),
  like the other secrets of the platform.
- **Content-Security-Policy.** `/sw.js` is served with its own CSP
  (`default-src 'self'`) and `Cache-Control: no-cache`, so a new worker is found
  at the next visit and the worker can only reach this origin. If you add a CSP
  to the whole site in your reverse proxy, keep `worker-src 'self'` and
  `manifest-src 'self'` (or a `default-src 'self'` that covers them); the
  worker uses no inline script and no `eval`.

## What is cached

| Path | Service worker |
|---|---|
| Page navigations (`/`, `/m`, `/alarms/42`…) | `index.html` of the installed release, from the cache |
| `/assets/*`, `/icons/*`, `/manifest.webmanifest`, `/avatar.png` | from the cache (listed at build time with a content hash) |
| `/api/*`, `/oauth/*`, `/.well-known/*`, `/mqtt`, `/health`, `/ready`, `/swagger`, `/metrics` | never: network only |
| other origins (map tiles, fonts) | never: the browser's own caching |

## API

| Method | Path | What |
|---|---|---|
| GET | `/api/push/config` | `{enabled, public_key, reason}` |
| GET | `/api/push/subscriptions` | the caller's devices |
| POST | `/api/push/subscriptions` | `{endpoint, keys: {p256dh, auth}, device_name}` → 201 `{id}`; 400 for an endpoint that is no push service, 409 over 20 devices, 503 when push is off |
| DELETE | `/api/push/subscriptions/:id` | remove one of the caller's devices |
| POST | `/api/push/unsubscribe` | `{endpoint}`: the device signing out |
| POST | `/api/push/test` | `{id?}`: a test to the caller's devices, whatever the preferences |
| GET / PUT | `/api/push/preferences` | `{enabled, min_severity, include_cleared, quiet_enabled, quiet_start, quiet_end, quiet_allow_critical, timezone}` |
| GET | `/api/favorites` | the caller's favorites in the organization, with the tag's or machine's place in the namespace |
| POST | `/api/favorites` | `{kind: "tag", tag_id}` or `{kind: "machine", path: "site/area/line/machine"}` |
| PUT | `/api/favorites/order` | `{ids: [...]}` |
| DELETE | `/api/favorites/:id` | |
| GET | `/api/alarms/:id` | one alarm with tag, gateway, area, site and the acknowledgement comment |
| POST | `/api/alarms/:id/ack` | now takes an optional `{comment}` (500 characters at most) |

Every path is scoped to the caller: another user's device or favorite is not
found; another organization's tag, machine or alarm is not found.

## Testing

- Go: `internal/push` (VAPID handling, subscriptions, preferences, payload,
  delivery against a fake push service that verifies the VAPID token and
  decrypts the payload with the subscription's keys; the database tests need
  `OPENEDGE_TEST_DSN`), `internal/notifications` (the push channel).
- Web: vitest for the service worker's decisions (`src/pwa/swCore.test.ts`),
  the push helpers, the alarm page's acknowledgement, the bottom bar.
- Acceptance (`test/acceptance/run.sh`, *Mobile app*): a stand-in push service
  (`test/acceptance/pushsink.py`, Python `cryptography` + `http_ece`, not the
  server's library) receives the alarm, checks the token and decrypts it; 410
  removes the subscription; another organization's user gets nothing;
  acknowledgement with a comment; favorites.
