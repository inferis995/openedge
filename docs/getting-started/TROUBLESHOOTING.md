# Risoluzione dei problemi

**"JWT_SECRET environment variable is required"**
```bash
echo "JWT_SECRET=$(openssl rand -hex 32)" >> .env && make restart
```

**Il container del driver non parte dopo la creazione di un gateway**
```bash
docker images | grep industrial-driver   # verificare che le immagini esistano
make start                               # compila le immagini mancanti
```

**L'accesso fallisce con "Invalid Credentials"**
```bash
docker compose logs core-api | grep "Bootstrap"
# Se non è stato creato alcun amministratore: make clean && make start
```

**L'edge risulta "Offline" nella dashboard**
```bash
# Verificare che l'edge pubblichi l'heartbeat ogni 30 s su sys/edge/{org_id}/ping
# Verificare che le credenziali MQTT coincidano con quelle nel .env dell'edge
docker compose logs mosquitto | grep "org-"
```

**Le consegne dei webhook falliscono**
```bash
# Verificare che l'URL del webhook sia raggiungibile pubblicamente
# Verificare la verifica della firma nel ricevitore
curl -X POST https://your-receiver.com/hook -d '{"test":true}'
# L'ultimo errore è salvato per ogni webhook: vederlo con GET /api/organizations/:id/webhooks
```

**Seguire i log**
```bash
make logs                           # tutti i servizi
docker compose logs -f core-api     # solo le API
docker compose logs -f mosquitto    # broker MQTT
```

**Reset completo (cancella tutti i dati)**
```bash
make clean && make start
```
