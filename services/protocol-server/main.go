// protocol-server is OpenEdge as a BACnet/IP device and as an OPC UA server
// for other supervisors (docs/modules/PROTOCOL_SERVERS.md).
//
// For every organization whose administrator turned a server on it runs that
// organization's own BACnet device (its UDP port, its device instance) and
// its own OPC UA endpoint (its TCP port, certificate, users, trust list),
// built from the points the organization exposes (protocol_server_points).
// Values are the platform's live values (Redis realtime:{tag}); writes, where
// allowed, go to core-api's write path (POST
// /api/protocol-servers/internal/write), which checks them like any other
// write: interlocks, scaling, signatures, audit as bacnet-server:org-N or
// opcua-server:org-N.
//
// High availability: only the active server of a pair serves (two devices
// with one instance on a BACnet network, or two endpoints answering for one
// plant, would confuse every client). A standby stops its servers and
// reports so.
package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/db"
)

func getEnv(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil {
		return v
	}
	return def
}

func main() {
	log.Println("[PROTOCOL-SERVER] starting")
	database, err := db.Connect(db.Config{
		Host:     getEnv("DB_HOST", "postgres"),
		Port:     getEnvInt("DB_PORT", 5432),
		User:     getEnv("DB_USER", "industrial_user"),
		Password: getEnv("DB_PASSWORD", "industrial_pass"),
		Database: getEnv("DB_NAME", "industrial_edge"),
		// A few queries every few seconds; the schema is core-api's.
		MaxOpenConns: 4, MaxIdleConns: 2, SkipMigrations: true,
	})
	if err != nil {
		log.Fatalf("[PROTOCOL-SERVER] database: %v", err)
	}
	defer func() { _ = database.Close() }()

	rdb := goredis.NewClient(&goredis.Options{
		Addr:     getEnv("REDIS_HOST", "redis") + ":" + getEnv("REDIS_PORT", "6379"),
		Password: os.Getenv("REDIS_PASSWORD"),
		DB:       getEnvInt("REDIS_DB", 0),
	})
	defer func() { _ = rdb.Close() }()

	m := newManager(database, rdb, cluster.FromEnv(database), &writeClient{
		url:   strings.TrimRight(getEnv("CORE_API_URL", "http://core-api:8080"), "/"),
		token: os.Getenv("PROTOCOL_SERVER_TOKEN"),
		http:  &http.Client{Timeout: 30 * time.Second}, // a write waits for the device
	})
	m.bindHost = getEnv("PROTOCOL_SERVER_BIND", "0.0.0.0")
	m.hostname = getEnv("PROTOCOL_SERVER_HOSTNAME", "")
	if m.hostname == "" {
		m.hostname, _ = os.Hostname()
	}
	if m.writes.token == "" {
		log.Println("[PROTOCOL-SERVER] PROTOCOL_SERVER_TOKEN is not set: every write from a BACnet or OPC UA client is refused")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go serveHealth(getEnv("PROTOCOL_SERVER_HEALTH_PORT", "8091"), database)
	m.run(ctx)
	m.stopAll()
	log.Println("[PROTOCOL-SERVER] stopped")
}

// serveHealth answers the container's health check: the database answers.
func serveHealth(port string, database *sql.DB) {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := database.PingContext(ctx); err != nil {
			http.Error(w, "database unreachable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("[PROTOCOL-SERVER] health endpoint: %v", err)
	}
}
