.PHONY: forecast-up forecast-down forecast-status forecast-logs forecast-import-model
.PHONY: build up start down restart logs clean help setup-env install-service uninstall-service onprem-tls onprem-tls-down backup-now backup-to-usb backup-full restore restore-test restore-undo restore-list restore-drop-previous restore-full update-rollback export-root-ca update update-check kiosk-linux lint lint-go lint-frontend test test-go test-frontend test-coverage swagger hooks-install version upgrade-test vps-up vps-compose-file vps-up-edge vps-down vps-logs vps-status preflight preflight-monitoring preflight-vps preflight-vps-monitoring coolify-build coolify-up coolify-down monitoring-up monitoring-down monitoring-logs build-cli install-cli monitoring-test-alert monitoring-check vps-up-monitoring

# ── Version (docs/development/RELEASES.md) ───────────────────────────────────────────────
# SemVer from the nearest vX.Y.Z tag; an untagged commit reads 3.20.1-315-gabc1234.
# Linked into every Go binary as internal/version and shown by
# `core-api --version`, `openedge version` and GET /api/system/version.
VERSION    ?= $(shell git describe --tags --match 'v[0-9]*.[0-9]*.[0-9]*' --dirty --always 2>/dev/null | sed 's/^v//')
COMMIT     ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_PKG = github.com/ralph/industrial-edge-middleware/internal/version
GO_LDFLAGS  = -s -w -X $(VERSION_PKG).Version=$(VERSION) -X $(VERSION_PKG).Commit=$(COMMIT) -X $(VERSION_PKG).Date=$(BUILD_DATE)

# The files the installation runs with, whichever they are (VPS, HA, serial).
COMPOSE         = ./scripts/compose.sh
COMPOSE_TLS     = $(COMPOSE) --profile tls
COMPOSE_VPS          = docker compose -f docker-compose.yml -f docker-compose.vps.yml
COMPOSE_VPS_EDGE     = docker compose -f docker-compose.yml -f docker-compose.vps.yml --profile edge
COMPOSE_VPS_MON      = docker compose -f docker-compose.yml -f docker-compose.vps.yml --profile monitoring
COMPOSE_COOLIFY = docker compose -f docker-compose.coolify.yml
COMPOSE_MONITORING = $(COMPOSE) --profile monitoring

## Create .env from example if missing; auto-generate JWT_SECRET if unset or placeholder
setup-env:
	@if [ ! -f .env ]; then \
		cp .env.example .env; chmod 600 .env; \
		echo "[setup] Created .env from .env.example"; \
	fi
	@if ! grep -q "^JWT_SECRET=" .env || grep -q "^JWT_SECRET=CHANGE_ME" .env; then \
		SECRET=$$(openssl rand -hex 32); \
		grep -v "^JWT_SECRET=" .env > .env.tmp && cat .env.tmp > .env; rm -f .env.tmp; \
		printf "JWT_SECRET=$$SECRET\n" >> .env; \
		echo "[setup] Generated JWT_SECRET"; \
	fi
	@if grep -q "^POSTGRES_PASSWORD=CHANGE_ME" .env; then \
		PG_PASS=$$(openssl rand -hex 16); \
		grep -v "^POSTGRES_PASSWORD=" .env > .env.tmp && cat .env.tmp > .env; rm -f .env.tmp; \
		printf "POSTGRES_PASSWORD=$$PG_PASS\n" >> .env; \
		echo "[setup] Generated POSTGRES_PASSWORD"; \
	fi
	@if grep -q "^MQTT_ADMIN_PASSWORD=CHANGE_ME" .env; then \
		MQTT_PASS=$$(openssl rand -hex 16); \
		grep -v "^MQTT_ADMIN_PASSWORD=" .env > .env.tmp && cat .env.tmp > .env; rm -f .env.tmp; \
		printf "MQTT_ADMIN_PASSWORD=$$MQTT_PASS\n" >> .env; \
		echo "[setup] Generated MQTT_ADMIN_PASSWORD"; \
	fi
	@if ! grep -q "^REDIS_PASSWORD=." .env; then \
		REDIS_PASS=$$(openssl rand -hex 24); \
		grep -v "^REDIS_PASSWORD=" .env > .env.tmp && cat .env.tmp > .env; rm -f .env.tmp; \
		printf "REDIS_PASSWORD=$$REDIS_PASS\n" >> .env; \
		echo "[setup] Generated REDIS_PASSWORD"; \
	fi
	@if ! grep -q "^GRAFANA_ADMIN_PASSWORD=" .env || grep -q "^GRAFANA_ADMIN_PASSWORD=CHANGE_ME" .env; then \
		GF_PASS=$$(openssl rand -hex 12); \
		grep -v "^GRAFANA_ADMIN_PASSWORD=" .env > .env.tmp && cat .env.tmp > .env; rm -f .env.tmp; \
		printf "GRAFANA_ADMIN_PASSWORD=$$GF_PASS\n" >> .env; \
		echo "[setup] Generated GRAFANA_ADMIN_PASSWORD"; \
	fi
	@if ! grep -q "^ENCRYPTION_KEY=" .env || grep -q "^ENCRYPTION_KEY=CHANGE_ME" .env; then \
		ENC_KEY=$$(openssl rand -hex 16); \
		grep -v "^ENCRYPTION_KEY=" .env > .env.tmp && cat .env.tmp > .env; rm -f .env.tmp; \
		printf "ENCRYPTION_KEY=$$ENC_KEY\n" >> .env; \
		echo "[setup] Generated ENCRYPTION_KEY (AES-256, exactly 32 bytes)"; \
	fi
	@if ! grep -q "^OPENEDGE_INITIAL_ADMIN_PASSWORD=" .env || grep -q "^OPENEDGE_INITIAL_ADMIN_PASSWORD=CHANGE_ME" .env; then \
		ADMIN_PASS=$$(openssl rand -base64 18 | tr -d '/+=' | cut -c1-20); \
		grep -v "^OPENEDGE_INITIAL_ADMIN_PASSWORD=" .env > .env.tmp && cat .env.tmp > .env; rm -f .env.tmp; \
		printf "OPENEDGE_INITIAL_ADMIN_PASSWORD=$$ADMIN_PASS\n" >> .env; \
		echo "[setup] Generated the initial admin password (shown by 'make start')"; \
	fi
	@echo "[setup] .env ready — all secrets auto-generated"

## Build all images — core services + all drivers (modbus/s7/opcua/mqtt/redis/lorawan)
build: setup-env
	$(COMPOSE) --profile drivers build

## Start services in background (images must already be built)
up: setup-env
	$(COMPOSE) up -d

## Build all images then start services  [RECOMMENDED for first run]
start: setup-env
	$(COMPOSE) --profile drivers build
	$(COMPOSE) up -d
	@echo ""
	@echo "OpenEdge is starting up."
	@echo "  Web UI:   http://localhost:${WEB_UI_PORT:-3000}"
	@echo "  Core API: http://localhost:8081"
	@echo "  Login:    admin / $$(grep '^OPENEDGE_INITIAL_ADMIN_PASSWORD=' .env | cut -d= -f2-)"
	@echo ""
	@echo "  This password was generated for this installation and is stored in .env."
	@echo "  It is a GLOBAL ADMIN: it can read every tenant and write to every PLC."
	@echo ""
	@echo "Tip: run 'make logs' to follow startup logs."

## Stop all running services
down:
	$(COMPOSE) down

## Stop then start all services
restart: down up

## Follow logs of all services
logs:
	$(COMPOSE) logs -f

## Full reset — DESTROYS ALL DATA including volumes (irreversible)
clean:
	$(COMPOSE) down -v

# ── On-prem service install (industrial PCs, runs at boot, survives reboots) ─
## Install OpenEdge as a systemd service on Linux. Idempotent.
##   sudo make install-service           # uses /opt/openedge (default)
##   sudo make install-service INSTALL_DIR=/home/user/openedge
install-service:
	./systemd/install.sh $(INSTALL_DIR)

## Remove the systemd service. Data and config are NOT touched.
uninstall-service:
	./systemd/install.sh --uninstall

# ── On-prem TLS (internal CA, no internet needed) ───────────────────────────
## Start the on-prem stack with internal TLS (Caddy `tls internal`, no internet needed).
## After first start: make export-root-ca → install cert on each operator PC once.
onprem-tls: setup-env
	$(COMPOSE) --profile drivers build
	$(COMPOSE_TLS) up -d
	@echo ""
	@echo "OpenEdge started with internal TLS."
	@echo "  Web UI:  https://$$(grep ^PUBLIC_HOST .env 2>/dev/null | cut -d= -f2 || echo openedge.local)"
	@echo "  Next:    make export-root-ca → install openedge-root-ca.crt on each operator PC."

## Stop the TLS stack
onprem-tls-down:
	$(COMPOSE_TLS) down

## Export Caddy's internal root CA so operators can trust it in their browsers.
export-root-ca:
	@docker exec openedge-caddy cat /data/caddy/pki/authorities/local/root.crt > openedge-root-ca.crt
	@echo "Wrote openedge-root-ca.crt — install it on each operator PC:"
	@echo "  Windows: import to 'Trusted Root Certification Authorities' (certmgr.msc)"
	@echo "  macOS:   double-click → Keychain → trust this cert"
	@echo "  Linux:   sudo cp openedge-root-ca.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates"

# ── Backup / restore (docs/deploy/DISASTER_RECOVERY.md) ──────────────────────
## Database backup, now, into backups/. Works with core-api stopped too.
backup-now:
	./scripts/backup.sh

## Everything needed to rebuild this server elsewhere, in one encrypted file:
## database, .env with its keys, broker users, certificates, Grafana.
##   make backup-full OUTPUT=/mnt/nas
backup-full:
	./scripts/backup-full.sh $(if $(OUTPUT),--output "$(OUTPUT)")

## Copy the newest backups to a USB key (found under /media/* or /mnt/*).
##   make backup-to-usb USB=/media/myusb   to say which one.
backup-to-usb:
	./scripts/backup-to-usb.sh $(USB)

## Restore the database from a backup, with the stack running. The current database is
## replaced only when the restored copy is complete, and is kept until restore-drop-previous.
##   make restore BACKUP=openedge_industrial_edge_20261224_030000.sql.gz
##   make restore BACKUP=... IDENTITY=/media/key/age-key.txt     (an encrypted one)
restore:
	@: $${BACKUP:?BACKUP is required: a file, or a name listed by make restore-list}
	./scripts/restore.sh "$(BACKUP)" --yes-i-have-a-recent-backup $(if $(IDENTITY),--identity "$(IDENTITY)")

## Does this backup restore? Into a scratch database, checked and deleted.
restore-test:
	@: $${BACKUP:?BACKUP is required: a file, or a name listed by make restore-list}
	./scripts/restore.sh "$(BACKUP)" --test $(if $(IDENTITY),--identity "$(IDENTITY)")

## The backups on this server, those of the web UI included
restore-list:
	./scripts/restore.sh --list

## Put back the database the last restore replaced (an earlier one: scripts/restore.sh --help)
restore-undo:
	./scripts/restore.sh --undo --yes

## Delete that database, and those of the restores before it, and free their space
restore-drop-previous:
	./scripts/restore.sh --drop-previous

## Rebuild this server from a backup-full archive (on an empty machine).
##   make restore-full BACKUP=openedge-full_....tar.age IDENTITY=/media/key/age-key.txt
restore-full:
	@: $${BACKUP:?BACKUP is required: an archive of make backup-full}
	./scripts/restore-full.sh "$(BACKUP)" $(if $(IDENTITY),--identity "$(IDENTITY)")

# ── Update ───────────────────────────────────────────────────────────────────
## Backup, new version, checks, and back to the current one if it does not work.
##   make update TO=v4.0.1   for that version instead of the newest one
##   make update YES=1       without questions (cron)
update:
	./scripts/update-onprem.sh $(if $(TO),--to "$(TO)") $(if $(YES),--yes)

## Show what an update would change, without changing anything.
update-check:
	./scripts/update-onprem.sh --check $(if $(TO),--to "$(TO)")

## Go back to the version of before the last update.
update-rollback:
	./scripts/update-onprem.sh --rollback $(if $(YES),--yes)

# ── Operator workstation setup ─────────────────────────────────────────────
## Configure a Linux PC as an HMI kiosk: browser autostarts in fullscreen.
##   make kiosk-linux URL=https://openedge.local
kiosk-linux:
	@: $${URL:?URL is required (e.g. URL=https://openedge.local)}
	./scripts/install-kiosk-linux.sh $(URL)

# ── VPS / Cloud deployment (Traefik + Let's Encrypt) ────────────────────────
## First-time VPS setup (interactive): installs Docker, configures TLS, starts stack.
## Prefer Coolify for a managed experience.
vps-init: setup-env
	bash deploy/cloud-init.sh

## Is .env fit for production? No placeholder or missing secrets (on-prem and cloud)
preflight:
	@bash scripts/preflight.sh

## Same check, plus what only matters when Grafana is published
preflight-monitoring:
	@bash scripts/preflight.sh .env --with-monitoring

preflight-vps:
	@bash scripts/preflight.sh .env --cloud

preflight-vps-monitoring:
	@bash scripts/preflight.sh .env --cloud --with-monitoring

# After this every "docker compose ..." here is about the VPS stack, also one
# written without the files.
vps-compose-file:
	@grep -q '^COMPOSE_FILE=' .env || { printf 'COMPOSE_FILE=docker-compose.yml:docker-compose.vps.yml\n' >> .env; echo "[vps] COMPOSE_FILE added to .env"; }

## Start the VPS stack (Traefik + Let's Encrypt + all services)
vps-up: setup-env preflight-vps vps-compose-file
	$(COMPOSE_VPS) build
	$(COMPOSE_VPS) up -d
	@echo ""
	@echo "OpenEdge VPS stack started."
	@echo "  Web UI: https://$$(grep ^PUBLIC_HOST .env 2>/dev/null | cut -d= -f2 || echo 'your-domain')"
	@echo "  MQTT:   mqtts://$$(grep ^PUBLIC_HOST .env 2>/dev/null | cut -d= -f2 || echo 'your-domain'):8883"

## Start the VPS stack WITH monitoring (Prometheus + Grafana + Loki + exporters).
## Grafana is published at grafana.$$PUBLIC_HOST, so it needs its own DNS A
## record and a real password — which is why this has its own preflight.
vps-up-monitoring: setup-env preflight-vps-monitoring vps-compose-file
	$(COMPOSE_VPS_MON) build
	$(COMPOSE_VPS_MON) up -d
	@echo ""
	@echo "OpenEdge VPS stack + monitoring started."
	@echo "  Grafana: https://grafana.$$(grep ^PUBLIC_HOST .env 2>/dev/null | cut -d= -f2 || echo 'your-domain')"
	@bash monitoring/after-up.sh

## Start the VPS stack + edge (driver-manager on the same VPS — all-in-one cloud)
vps-up-edge: setup-env preflight-vps vps-compose-file
	$(COMPOSE_VPS_EDGE) build
	# driver-manager starts each gateway's driver from these images; built
	# only, never started here (it runs them per gateway).
	$(COMPOSE_VPS_EDGE) --profile drivers build
	$(COMPOSE_VPS_EDGE) up -d
	@echo ""
	@echo "OpenEdge VPS + Edge stack started (server + drivers on same machine)."
	@echo "  Web UI: https://$$(grep ^PUBLIC_HOST .env 2>/dev/null | cut -d= -f2 || echo 'your-domain')"
	@echo "  MQTT:   mqtts://$$(grep ^PUBLIC_HOST .env 2>/dev/null | cut -d= -f2 || echo 'your-domain'):8883"

## Stop the VPS stack
vps-down:
	$(COMPOSE_VPS) down

## Follow VPS logs
vps-logs:
	$(COMPOSE_VPS) logs -f

## Show VPS service health
vps-status:
	$(COMPOSE_VPS) ps
	@echo ""
	@DOMAIN=$$(grep ^PUBLIC_HOST .env 2>/dev/null | cut -d= -f2 || echo 'localhost'); \
	 echo "  Checking https://$$DOMAIN/health ..."; \
	 curl -fsSLo /dev/null -w "  HTTP %%{http_code}  %%{time_total}s\n" "https://$$DOMAIN/health" 2>/dev/null || \
	 echo "  Not reachable yet (TLS cert may still be issuing)"

# ── Coolify deployment (recommended for cloud) ────────────────────────────────
## Build images locally — used when Coolify builds from git
coolify-build: setup-env
	$(COMPOSE_COOLIFY) build

## Test Coolify compose locally before pushing (server only)
coolify-up: setup-env
	$(COMPOSE_COOLIFY) up -d

## Test Coolify compose locally + driver-manager (all-in-one)
coolify-up-edge: setup-env
	$(COMPOSE_COOLIFY) --profile edge up -d

## Stop local Coolify test stack
coolify-down:
	$(COMPOSE_COOLIFY) down

# ── Forecasting model (Timestral on CPU, optional) ───────────────────────────
## The statistical engine is always on; these add the model. STACK picks the
## compose files: onprem (default), vps or coolify. See docs/modules/FORECASTING.md.
STACK ?= onprem
ifeq ($(STACK),vps)
FORECAST_COMPOSE = $(COMPOSE_VPS)
else ifeq ($(STACK),coolify)
FORECAST_COMPOSE = $(COMPOSE_COOLIFY)
else
FORECAST_COMPOSE = $(COMPOSE)
endif

## Start the model and point core-api at it (first start downloads the weights)
forecast-up: setup-env
	@grep -q '^FORECASTER_URL=' .env || { printf 'FORECASTER_URL=http://forecaster:8000\n' >> .env; echo "[forecast] FORECASTER_URL added to .env"; }
	$(FORECAST_COMPOSE) --profile forecast build forecaster
	$(FORECAST_COMPOSE) --profile forecast up -d forecaster
	$(FORECAST_COMPOSE) up -d core-api
	@echo ""
	@echo "Forecaster starting. The first start downloads the model weights:"
	@echo "  make forecast-status    # ready when it says \"status\": \"ok\""

## Stop the model and go back to the statistical engine only
forecast-down:
	@sed -i.bak '/^FORECASTER_URL=/d' .env && rm -f .env.bak
	$(FORECAST_COMPOSE) --profile forecast stop forecaster
	$(FORECAST_COMPOSE) up -d core-api

## Is the model loaded? (answers from inside the container)
forecast-status:
	@$(FORECAST_COMPOSE) --profile forecast exec forecaster python -c "import urllib.request,json; \
	r=urllib.request.urlopen('http://127.0.0.1:8000/health', timeout=5); print(json.dumps(json.load(r)))" \
	|| echo "Not ready: see make forecast-logs"

## Follow the model's logs
forecast-logs:
	$(FORECAST_COMPOSE) --profile forecast logs -f forecaster

## Server without internet: copy weights downloaded elsewhere into the volume.
##   make forecast-import-model DIR=./Timestral-28M   (config.json + model.safetensors)
## then set TIMESTRAL_MODEL=/models/Timestral-28M and HF_HUB_OFFLINE=1 in .env
forecast-import-model:
	@: $${DIR:?DIR is required: a folder with config.json and model.safetensors}
	@test -f "$(DIR)/config.json" -a -f "$(DIR)/model.safetensors" || { echo "$(DIR) must contain config.json and model.safetensors"; exit 1; }
	$(FORECAST_COMPOSE) --profile forecast run --rm --no-deps -v "$(abspath $(DIR)):/src:ro" --entrypoint sh forecaster \
		-c 'mkdir -p /models/$(notdir $(abspath $(DIR))) && cp /src/config.json /src/model.safetensors /models/$(notdir $(abspath $(DIR)))/ && ls -l /models/$(notdir $(abspath $(DIR)))'
	@echo "Now set TIMESTRAL_MODEL=/models/$(notdir $(abspath $(DIR))) and HF_HUB_OFFLINE=1 in .env, then make forecast-up"

# ── Observability (Prometheus + Grafana + Loki) ──────────────────────────────
MONITORING_SERVICES = prometheus grafana alertmanager loki alloy postgres-exporter redis-exporter node-exporter mosquitto-exporter

## Start full stack + monitoring (Prometheus, Grafana, Alertmanager, Loki, Alloy + 4 exporters)
monitoring-up: setup-env
	$(COMPOSE) --profile drivers --profile monitoring build
	$(COMPOSE_MONITORING) up -d
	@echo ""
	@echo "Monitoring stack started."
	@echo "  Grafana:      http://localhost:3001  (admin / GRAFANA_ADMIN_PASSWORD in .env)"
	@echo "  Prometheus:   http://localhost:9090"
	@echo "  AlertManager: http://localhost:9093"
	@bash monitoring/after-up.sh

## Stop the monitoring stack (leaves core services running)
# By name, not "down": with a profile that takes the whole project with it, the
# plant's database, broker and drivers included.
monitoring-down:
	$(COMPOSE_MONITORING) stop $(MONITORING_SERVICES)

## Follow monitoring logs
monitoring-logs:
	$(COMPOSE_MONITORING) logs -f prometheus grafana alertmanager loki alloy

## Send a test alert through Alertmanager to every configured channel
monitoring-test-alert:
	@bash monitoring/test-alert.sh

## Check the monitoring configuration and test every alert rule (needs Docker)
monitoring-check:
	@bash monitoring/tests/run.sh

# ── Code quality ─────────────────────────────────────────────────────────────
## Run all linters (Go + frontend)
lint: lint-go lint-frontend

## Run golangci-lint on Go code
lint-go:
	golangci-lint run ./...

## Run ESLint + TypeScript type-check on frontend
lint-frontend:
	cd services/web-ui && npm run lint && npx tsc --noEmit

## Run all tests (Go + frontend)
test: test-go test-frontend

## Run Go tests with race detector
test-go:
	JWT_SECRET=local-test-secret-key-minimum-32-chars go test -race ./internal/... ./services/...

## Run end-to-end acceptance tests against a RUNNING stack.
## Start it first (make start), then: make test-e2e
## These cross process boundaries — they catch the "both halves correct, wired
## to nothing" defects that unit tests structurally cannot see.
test-e2e:
	@echo "Expecting the stack at $${E2E_API_URL:-http://127.0.0.1:8081} — run 'make start' first."
	go test -tags=e2e -v -timeout=10m ./test/e2e/...

## Run frontend unit tests (single run, no watch)
test-frontend:
	cd services/web-ui && npm run test:run

## Run all tests with coverage reports
test-coverage:
	JWT_SECRET=local-test-secret-key-minimum-32-chars go test -race -coverprofile=coverage.out ./internal/... && \
	go tool cover -func=coverage.out | tail -1 && \
	cd services/web-ui && npm run test:coverage

## Build the OpenEdge CLI binary → bin/openedge
build-cli:
	@mkdir -p bin
	go build -ldflags="$(GO_LDFLAGS)" -o bin/openedge ./services/cli/
	@echo "[cli] Built → bin/openedge"

## Install the OpenEdge CLI to /usr/local/bin (requires sudo)
install-cli: build-cli
	sudo cp bin/openedge /usr/local/bin/openedge
	@echo "[cli] Installed → /usr/local/bin/openedge"
	@echo "      Run: openedge login --url https://your-openedge.com"

## Print the version a build from this checkout carries (docs/development/RELEASES.md)
version:
	@echo "$(VERSION) ($(COMMIT))"

## Upgrade test: the previous release migrated to this checkout (test/upgrade/run.sh, needs root + Postgres)
upgrade-test:
	sudo env "PATH=$$PATH" test/upgrade/run.sh

## Regenerate Swagger/OpenAPI docs
swagger:
	swag init -g services/core-api/main.go -o docs/reference/api --parseDependency

## Install git hooks via lefthook
hooks-install:
	lefthook install

## Show available targets
help:
	@echo ""
	@echo "  ── Self-Hosted / On-Prem ──────────────────────────────────"
	@echo "  make start           Build + start (first run, HTTP :3000)"
	@echo "  make onprem-tls      Build + start with HTTPS :443 (internal CA)"
	@echo "  make up              Start (images already built)"
	@echo "  make down            Stop all services"
	@echo "  make restart         Stop then start"
	@echo "  make logs            Follow logs"
	@echo "  make clean           Stop and DELETE all data (irreversible)"
	@echo "  make install-service Register as systemd service (auto-start at boot)"
	@echo "  make export-root-ca  Export Caddy CA cert for operator PCs"
	@echo ""
	@echo "  ── Cloud / VPS (Traefik + Let's Encrypt) ──────────────────"
	@echo "  make vps-up          Start VPS stack (server only)"
	@echo "  make vps-up-edge     Start VPS stack + driver-manager (all-in-one)"
	@echo "  make vps-down        Stop VPS stack"
	@echo "  make vps-logs        Follow VPS logs"
	@echo "  make vps-status      Health check"
	@echo ""
	@echo "  ── Coolify (recommended for cloud) ─────────────────────────"
	@echo "  make coolify-build   Build images for Coolify"
	@echo "  make coolify-up      Test Coolify compose locally (server only)"
	@echo "  make coolify-up-edge Test Coolify compose locally + driver-manager"
	@echo ""
	@echo "  ── Backup / Restore ────────────────────────────────────────"
	@echo "  make backup-now      Database backup, now"
	@echo "  make backup-full     Everything needed to rebuild this server, encrypted"
	@echo "  make backup-to-usb   Copy the newest backups to a USB disk"
	@echo "  make restore-list    The backups on this server"
	@echo "  make restore-test BACKUP=<file>  Does it restore? (changes nothing)"
	@echo "  make restore BACKUP=<file>       Database restore (then restore-undo to go back)"
	@echo "  make restore-full BACKUP=<file>  Rebuild a new server from a backup-full archive"
	@echo ""
	@echo "  ── Update ──────────────────────────────────────────────────"
	@echo "  make update-check    What an update would change"
	@echo "  make update          Backup, new version, checks, back by itself if it fails"
	@echo "  make update-rollback Back to the version of before the last update"
	@echo ""
	@echo "  ── Monitoring ──────────────────────────────────────────────"
	@echo "  make monitoring-up   Start Prometheus + Grafana + Loki"
	@echo "  make monitoring-down Stop monitoring stack (the plant keeps running)"
	@echo "  make monitoring-test-alert  Send a test alert to every channel"
	@echo "  make monitoring-check       Check configuration and alert rules"
	@echo ""
	@echo "  ── CLI ─────────────────────────────────────────────────────"
	@echo "  make build-cli       Build openedge CLI → bin/openedge"
	@echo "  make install-cli     Install openedge CLI → /usr/local/bin/openedge"
	@echo "  make version         Version a build from this checkout carries"
	@echo "  make upgrade-test    Previous release → this checkout, data intact (root)"
	@echo ""
	@echo "  ── Quality ─────────────────────────────────────────────────"
	@echo "  make lint            Run all linters"
	@echo "  make test            Run all tests"
	@echo ""
