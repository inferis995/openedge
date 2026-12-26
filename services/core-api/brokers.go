package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// connectBroker makes the first connection. The client keeps trying by itself
// until it succeeds, and reconnects by itself for as long as the process runs.
func connectBroker(name string, c *mqtt.Client) {
	if err := c.Connect(); err != nil {
		slog.Warn(name+" broker not reachable yet — still trying; everything starts by itself when it is", "error", err)
		return
	}
	slog.Info(name + " connected")
}

// brokerProblem is what /ready says about the broker, "" when all is well.
func brokerProblem(c *mqtt.Client) string {
	if !c.IsConnected() {
		return "not connected"
	}
	if missing := c.Unsubscribed(); len(missing) > 0 {
		return "not subscribed to " + strings.Join(missing, ", ")
	}
	return ""
}

// alarmKey puts the events of one alarm rule on one worker: its clear must
// not overtake its raise.
func alarmKey(payload []byte) string {
	var k struct {
		DefinitionID int `json:"definition_id"`
		TagID        int `json:"tag_id"`
	}
	_ = json.Unmarshal(payload, &k)
	return fmt.Sprintf("%d/%d", k.DefinitionID, k.TagID)
}

// handleMQTTWrite carries out a write command from sys/write/{org}/….
//
// Any login of the organization can publish there, the edge installer's
// included: only organizations the platform administrator enabled accept
// writes this way (handlers.MQTTWriteOrgsSetting, System > MQTT).
func handleMQTTWrite(topic string, payload []byte, retained bool, db *sql.DB, mqttClient *mqtt.Client) {
	if len(payload) == 0 {
		return // a retained request removed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	org, ok := handlers.MQTTWriteAllowed(ctx, db, topic)
	cancel()
	if retained {
		refuseRetained(db, mqttClient, topic, "mqtt", org)
		return
	}
	if !ok {
		log.Printf("[WRITE CMD] REJECTED write on %q: organization %d does not accept writes over MQTT (System > MQTT)", topic, org)
		audit.LogSystem(db, fmt.Sprintf("mqtt:org-%d", org), audit.Entry{
			Action: "tag.write", Success: false,
			Details: map[string]interface{}{"topic": topic, "error": "writes over MQTT not enabled for this organization"},
		})
		return
	}
	handleWriteCommand(topic, payload, db, mqttClient, "mqtt")
}

// refuseRetained refuses a write request that a broker kept, and removes it. The
// broker gives it to core-api at every start: the setpoint of a week ago would
// go to the machine again, whatever was set since.
func refuseRetained(db *sql.DB, broker uns.Publisher, topic, via string, org int) {
	log.Printf("[WRITE CMD] REJECTED retained write request on %q", topic)
	if err := uns.Clear(broker, topic); err != nil {
		log.Printf("[WRITE CMD] it is still on the broker: %v", err)
	}
	if org > 0 {
		audit.LogSystem(db, fmt.Sprintf("%s:org-%d", via, org), audit.Entry{Action: "tag.write", Success: false,
			Details: map[string]interface{}{"org_id": org, "topic": topic, "via": via, "error": "retained write request"}})
	}
}

// newCloudClient is the connection to the cloud broker, for the write commands
// that come from it. Not connected yet.
func newCloudClient(cfg *CloudMQTTConfig, commands *realtimeShards, db *sql.DB, local *mqtt.Client) *mqtt.Client {
	log.Printf("[CLOUD MQTT] cloud broker: %s:%d", cfg.Host, cfg.Port)
	c := mqtt.NewClient(mqtt.Config{
		Host:          cfg.Host,
		Port:          cfg.Port,
		Scheme:        mqtt.SchemeForPort(cfg.Port),
		ClientID:      fmt.Sprintf("core-api-cloud-%d", time.Now().Unix()),
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
		Username:      cfg.Username,
		Password:      cfg.Password,
		Secondary:     true, // /metrics speaks of the plant's broker
	})
	_ = c.SubscribeRetained(cfg.Prefix+"/sys/write/#", func(topic string, payload []byte, retained bool) {
		if len(payload) == 0 {
			return // a retained request removed
		}
		commands.run("", func() {
			// {prefix}/sys/write/{org_id}/... -> sys/write/{org_id}/...
			cleanTopic := strings.TrimPrefix(topic, cfg.Prefix+"/")
			log.Printf("[CLOUD MQTT] Received write command from cloud: %s -> %s", topic, cleanTopic)
			// The organization comes from a topic anybody on the cloud
			// broker can choose: only those the platform administrator
			// enabled accept writes from it (handlers.CloudWriteOrgsSetting).
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			org, ok := handlers.CloudWriteAllowed(ctx, db, cleanTopic)
			cancel()
			if !ok {
				log.Printf("[CLOUD MQTT] REJECTED write on %q: organization %d does not accept writes from the cloud broker (System > Cloud sync)", topic, org)
				return
			}
			if retained {
				refuseRetained(db, c, topic, "cloud", org)
				return
			}
			handleWriteCommand(cleanTopic, payload, db, local, "cloud")
		})
	})
	return c
}

// recoverRequests answers 500 when a handler panics, and reports the panic
// like those of the background work (see internal/bg): by route in the
// counter, with the stack and without the request's headers in the log.
func recoverRequests() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, r interface{}) {
		bg.Recovered("http "+c.Request.Method+" "+c.FullPath(), r)
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}

// newHTTPServer is the API's server.
//
// Only the headers and idle connections have a time limit: a client that
// dribbles its headers would otherwise hold a connection for ever, and enough
// of them all there are. There is deliberately no ReadTimeout or WriteTimeout:
// they count from the start of the request to its last byte, and a backup
// being uploaded, a year of history being exported and a WebSocket all last
// longer than any limit that would mean something. Handlers that wait on a
// slow client set their own (see handlers.wsConn).
func newHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
}
