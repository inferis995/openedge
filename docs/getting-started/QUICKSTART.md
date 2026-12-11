# Avvio rapido

Avviare OpenEdge su una macchina con Docker, accedere e collegare il primo PLC.
Per le installazioni di produzione vedere [deploy/DEPLOYMENT.md](../deploy/DEPLOYMENT.md).

## Prerequisiti

**Docker Desktop**: [download](https://www.docker.com/products/docker-desktop/)

**`make`**:

| Sistema operativo | Comando |
|----|---------|
| Ubuntu / Debian | `sudo apt install make` |
| RHEL / Fedora | `sudo dnf install make` |
| Mac | `xcode-select --install` |
| Windows | Usare `windows/openedge.bat`: `make` non serve |

## Avvio

```bash
git clone https://github.com/inferis995/openedge.git
cd openedge

make start           # compila le immagini + avvia tutti i servizi
# Attendere circa 30 s
curl http://localhost:8081/ready
# {"status":"ready","db":"ok","redis":"ok"}
```

Aprire **http://localhost:3000**. Accesso: `admin` / `admin123`

> Cambiare la password predefinita subito dopo il primo accesso.

## Porte dei servizi in locale

| Servizio | Porta |
|---------|------|
| Web UI | 3000 |
| Core API | 8081 |
| Broker MQTT | 18830 |
| PostgreSQL | 5432 |
| Redis | 6379 |

## Configurazione

## Variabili d'ambiente

```bash
# Sicurezza: generare con openssl rand -base64 32
JWT_SECRET=<stringa casuale di almeno 32 caratteri>

# Database
POSTGRES_DB=industrial_edge
POSTGRES_USER=industrial_user
POSTGRES_PASSWORD=<password robusta>

# MQTT
MQTT_ADMIN_USER=core-api
MQTT_ADMIN_PASSWORD=<password robusta>

# Hostname pubblico (usato per HTTPS, MQTT/TLS, link di invito)
PUBLIC_HOST=app.yourdomain.com
ACME_EMAIL=you@email.com           # per le notifiche di Let's Encrypt

# Facoltativo: password iniziale dell'amministratore (altrimenti admin123)
OPENEDGE_INITIAL_ADMIN_PASSWORD=<password>
```

Per lo sviluppo locale `make start` genera automaticamente `.env` da `.env.example`.

## SMTP (per le e-mail di invito e il reset della password)

Da impostare nella UI dopo il primo accesso: **Impostazioni → Notifiche**

| Impostazione | Esempio |
|---------|---------|
| Host SMTP | smtp.gmail.com |
| Porta SMTP | 587 (STARTTLS) o 465 (TLS) |
| Nome utente | your@gmail.com |
| Password | password per le app di Gmail |
| Mittente | noreply@yourdomain.com |

Senza SMTP inviti e reset della password funzionano comunque: core-api scrive
nel log l'URL con il token, che si può inviare a mano.

## Requisiti di sistema

| | Minimo | Consigliato (oltre 100 tag, oltre 5 organizzazioni) |
|-|---------|----------------------------------|
| CPU | 2 core | 4 core |
| RAM | 4 GB | 8 GB |
| Disco | 20 GB SSD | 100 GB SSD |

## Prossimi passi

- La procedura guidata **Nuovo impianto** nella barra laterale crea un sito, un'area, un gateway e i suoi tag.
- Importare i tag in blocco: [reference/API.md](../reference/API.md#formato-di-importazione-dei-tag).
- Un impianto dimostrativo realistico con un solo comando: [scripts/demo](../../scripts/demo/README.md).
- I ruoli e il flusso di onboarding dei clienti: [ROLES_AND_ONBOARDING.md](ROLES_AND_ONBOARDING.md).
- Qualcosa non funziona: [TROUBLESHOOTING.md](TROUBLESHOOTING.md).
