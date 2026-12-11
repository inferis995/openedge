# Troubleshooting

**"JWT_SECRET environment variable is required"**
```bash
echo "JWT_SECRET=$(openssl rand -hex 32)" >> .env && make restart
```

**Driver container doesn't start after creating a gateway**
```bash
docker images | grep industrial-driver   # check images exist
make start                               # builds images if missing
```

**Login fails with "Invalid Credentials"**
```bash
docker compose logs core-api | grep "Bootstrap"
# If no admin was seeded: make clean && make start
```

**Edge shows "Offline" in dashboard**
```bash
# Check edge is publishing heartbeats every 30s to sys/edge/{org_id}/ping
# Check MQTT credentials match what's in the edge .env
docker compose logs mosquitto | grep "org-"
```

**Webhook deliveries failing**
```bash
# Check webhook URL is publicly reachable
# Check signature verification in your receiver
curl -X POST https://your-receiver.com/hook -d '{"test":true}'
# Last error is stored per webhook — check via GET /api/organizations/:id/webhooks
```

**Follow logs**
```bash
make logs                           # all services
docker compose logs -f core-api     # API only
docker compose logs -f mosquitto    # MQTT broker
```

**Full reset (deletes all data)**
```bash
make clean && make start
```
