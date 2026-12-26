package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/edgesync"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	iemqtt "github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

const (
	// Timing
	pollInterval          = 10 * time.Second
	imagePullTimeout      = 5 * time.Minute
	containerStartTimeout = 30 * time.Second
	containerStopTimeout  = 10 * time.Second

	// Retry configuration
	maxPullRetries  = 3
	maxStartRetries = 5
	retryBaseDelay  = 1 * time.Second
	retryMaxDelay   = 30 * time.Second

	// Docker
	dockerNetworkName = "industrial-network"

	// Error codes
	ErrCodeImagePull       = "ERR_DRIVER_IMAGE_PULL"
	ErrCodeContainerCreate = "ERR_DRIVER_CREATE"
	ErrCodeContainerStart  = "ERR_DRIVER_START"
	ErrCodeDBQuery         = "ERR_DB_QUERY"
	ErrCodeDBConnect       = "ERR_DB_CONNECT"
)

// Resource limits per driver type (CPU in nanoseconds, memory in bytes)
type ResourceLimits struct {
	CPU    int64
	Memory int64
}

var driverResourceLimits = map[string]ResourceLimits{
	"S7":          {CPU: 500000000, Memory: 128 * 1024 * 1024},  // 0.5 CPU, 128MB
	"MODBUS_TCP":  {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB
	"MQTT":        {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB
	"OPC_UA":      {CPU: 1000000000, Memory: 256 * 1024 * 1024}, // 1.0 CPU, 256MB
	"LORAWAN":     {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB — event-driven, low overhead
	"BACNET_IP":   {CPU: 500000000, Memory: 128 * 1024 * 1024},  // 0.5 CPU, 128MB — a building network can hold tens of thousands of points
	"KNX_IP":      {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB — event-driven, a bus carries tens of telegrams a second
	"MBUS":        {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB — meters at 2400 baud
	"SNMP":        {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB — one agent, polled every few seconds
	"ETHERNET_IP": {CPU: 500000000, Memory: 128 * 1024 * 1024},  // 0.5 CPU, 128MB — a controller with thousands of tags
	"WMBUS":       {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB — a radio stick, telegrams every few seconds
	"IEC_104":     {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB — one station, events as they happen
	"DNP3":        {CPU: 250000000, Memory: 64 * 1024 * 1024},   // 0.25 CPU, 64MB — one outstation, polled and unsolicited
}

// GatewayState tracks the current state of a gateway container
type GatewayState struct {
	Gateway           models.Gateway
	ContainerID       string
	Running           bool
	ConsecutiveErrors int
	LastError         string
	LastErrorTime     time.Time
	CooldownUntil     time.Time     // skip start attempts until this instant
	CooldownBackoff   time.Duration // current cooldown length (doubles up to failureCooldownMax)
}

// GatewayStatus represents the status published to MQTT
type GatewayStatus struct {
	GatewayID   int    `json:"gateway_id"`
	Status      string `json:"status"` // online, offline, error
	ContainerID string `json:"container_id,omitempty"`
	Error       string `json:"error,omitempty"`
	Timestamp   int64  `json:"timestamp"`
	DriverType  string `json:"driver_type"`
}

// MQTTClient interface for publishing status
type MQTTClient interface {
	Publish(topic string, payload interface{}) error
	PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error
}

// Manager manages driver container lifecycle
type Manager struct {
	database          *sql.DB
	dbCfg             db.Config
	dockerClient      *client.Client
	gatewayStates     map[int]*GatewayState
	mu                sync.RWMutex
	ctx               context.Context
	cancel            context.CancelFunc
	networkID         string
	consecutiveErrors int
	mqttClient        MQTTClient

	// orgID is the plant this box belongs to. Used to refuse OTA commands
	// addressed to somebody else's organization: the broker's permissions
	// already confine delivery, but a subscription is a wildcard and code that
	// relies on the broker for its authorization has no answer the day the
	// broker is misconfigured.
	orgID int

	// onBox is true when this driver-manager runs on an edge box: it mirrors
	// its configuration from the platform (CORE_API_URL is set), and that
	// mirror already holds only the gateways this box is responsible for. On
	// the server it is false, and the ownership rule decides which gateways
	// the server polls itself — see edgesync.ServerGateways.
	onBox bool

	// node is this server in an active/standby pair (OPENEDGE_HA_MODE):
	// drivers run only on the active one. role is the last one seen.
	node *cluster.Node
	role string

	// The drivers' database login, once known (privileges.go). Guarded by mu.
	driverDBUser, driverDBPassword string

	// Per-image pull cooldown: a registry that keeps failing must not cost
	// every sync cycle 15 minutes of serial retries, starving the other
	// gateways. Guarded by pullMu (pre-pull runs outside m.mu).
	pullMu       sync.Mutex
	pullFailures map[string]pullFailState

	// The spool volumes of deleted gateways, since when, and when that was
	// last looked at (spool.go).
	spoolsGone      map[string]time.Time
	spoolsCheckedAt time.Time
}

type pullFailState struct {
	failures int
	nextTry  time.Time
}

// failureCooldown returns an exponential cooldown: 5 min doubling up to 1 h.
func failureCooldown(failures int) time.Duration {
	d := 5 * time.Minute
	for i := 1; i < failures && d < time.Hour; i++ {
		d *= 2
	}
	if d > time.Hour {
		d = time.Hour
	}
	return d
}

func main() {
	log.Println("[DRIVER-MANAGER] Starting driver-manager...")

	// Connect to PostgreSQL
	dbCfg := db.Config{
		Host:     getEnv("DB_HOST", "postgres"),
		Port:     getEnvInt("DB_PORT", 5432),
		User:     getEnv("DB_USER", "industrial_user"),
		Password: getEnv("DB_PASSWORD", "industrial_pass"),
		Database: getEnv("DB_NAME", "industrial_edge"),
	}

	database, err := db.Connect(dbCfg)
	if err != nil {
		log.Fatalf("[DRIVER-MANAGER] Failed to connect to database: %v", err)
	}
	defer database.Close()
	log.Println("[DRIVER-MANAGER] Connected to PostgreSQL")

	// Create Docker client
	dockerClient, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		log.Fatalf("[DRIVER-MANAGER] Failed to create Docker client: %v", err)
	}
	defer dockerClient.Close()
	log.Println("[DRIVER-MANAGER] Connected to Docker daemon")

	// Create context with cancellation
	ctx, cancel := context.WithCancel(context.Background())

	// Create MQTT client for status publishing.
	// Mosquitto has allow_anonymous false — credentials are required.
	mqttClient := newMQTTStatusClient(
		getEnv("MQTT_HOST", "mosquitto"),
		getEnvInt("MQTT_PORT", 1883),
		getEnv("MQTT_USERNAME", ""),
		getEnv("MQTT_PASSWORD", ""),
	)

	// Create manager instance
	manager := &Manager{
		database:      database,
		dbCfg:         dbCfg,
		dockerClient:  dockerClient,
		gatewayStates: make(map[int]*GatewayState),
		pullFailures:  make(map[string]pullFailState),
		ctx:           ctx,
		cancel:        cancel,
		mqttClient:    mqttClient,
		orgID:         getEnvInt("ORG_ID", 0),
		onBox:         getEnv("CORE_API_URL", "") != "",
		node:          cluster.FromEnv(database),
	}

	// Get or create Docker network
	if err := manager.ensureNetwork(); err != nil {
		log.Printf("[DRIVER-MANAGER] WARNING: Failed to setup Docker network: %v", err)
	}

	// Initial sync
	if err := manager.syncGateways(); err != nil {
		log.Printf("[DRIVER-MANAGER] Initial gateway sync failed: %v", err)
	}

	// Subscribe to OTA and restart commands from core-api.
	go manager.startOTASubscriber(
		getEnv("MQTT_HOST", "mosquitto"),
		getEnvInt("MQTT_PORT", 1883),
	)

	// OTA update poller: checks /api/edge/update-check every 5 minutes.
	// Reads CORE_API_URL and CORE_API_TOKEN from env. If those are not set,
	// the poller logs a warning and exits early — it never blocks startup.
	go runUpdatePoller(
		ctx,
		getEnv("ORG_ID", "0"),
		agentVersion(),
		getEnv("CORE_API_URL", ""),
		getEnv("CORE_API_TOKEN", ""),
	)

	// Mirror the configuration from the central platform into this box's own
	// database. Everything below reads the local copy, so the plant goes on
	// being polled whether or not the link is up.
	go runConfigSync(ctx, database, getEnv("CORE_API_URL", ""), getEnv("CORE_API_TOKEN", ""), mqttClient.client)

	// Start polling loop
	go manager.pollLoop()

	// Local health HTTP server for Docker health checks
	go startHealthServer(getEnv("HEALTH_PORT", "8081"))

	// Heartbeat to core API (sends org status every 30s)
	apiURL := getEnv("CORE_API_URL", "")
	apiToken := getEnv("CORE_API_TOKEN", "")
	agentVer := agentVersion()
	orgIDStr := getEnv("ORG_ID", "0")
	orgIDInt := 0
	if v, err := strconv.Atoi(orgIDStr); err == nil {
		orgIDInt = v
	}
	if apiURL != "" && apiToken != "" && orgIDInt > 0 {
		go runHeartbeat(orgIDInt, apiURL, apiToken, agentVer)
	}

	// MQTT watchdog — reconnects if broker drops
	brokerURL := fmt.Sprintf("tcp://%s:%d", getEnv("MQTT_HOST", "mosquitto"), getEnvInt("MQTT_PORT", 1883))
	watchdogOpts := mqtt.NewClientOptions().
		AddBroker(brokerURL).
		SetClientID("driver-manager-watchdog").
		SetUsername(getEnv("MQTT_USERNAME", "")).
		SetPassword(getEnv("MQTT_PASSWORD", "")).
		SetAutoReconnect(true)
	watchdogClient := mqtt.NewClient(watchdogOpts)
	if tok := watchdogClient.Connect(); tok.Wait() && tok.Error() == nil {
		go runMQTTWatchdog(watchdogClient, brokerURL, "driver-manager-watchdog")
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("[DRIVER-MANAGER] Shutting down driver-manager...")
	cancel()

	// Stop all managed containers
	manager.stopAllContainers()
}

// mqttStatusClient publishes gateway status over a real MQTT connection.
// The previous implementation POSTed HTTP to the broker's raw MQTT port,
// which no broker understands — health updates were silently lost.
type mqttStatusClient struct {
	client *iemqtt.Client
}

func newMQTTStatusClient(host string, port int, username, password string) *mqttStatusClient {
	c := iemqtt.NewClient(iemqtt.Config{
		Host:          host,
		Port:          port,
		ClientID:      fmt.Sprintf("driver-manager-status-%d", time.Now().Unix()),
		Username:      username,
		Password:      password,
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
	})
	if err := c.Connect(); err != nil {
		// AutoReconnect keeps retrying in the background; publishes fail
		// with an error (logged by callers) until the connection is up.
		log.Printf("[MQTT-STATUS] Initial connect failed (will retry in background): %v", err)
	}
	return &mqttStatusClient{client: c}
}

func (m *mqttStatusClient) Publish(topic string, payload interface{}) error {
	return m.PublishWithQoS(topic, payload, 1, false)
}

func (m *mqttStatusClient) PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return m.client.PublishWithQoS(topic, payloadBytes, qos, retained)
}

// ensureNetwork chooses the Docker network the drivers are started on.
//
// It has to be the broker's. Docker isolates bridge networks from each other,
// so a driver on any other network reaches the external device or broker it
// reads, and then cannot hand a single value to the internal broker. The
// manager used to look for a network named "industrial-network", which no
// compose file defines: it created one, and every driver it started was cut
// off from mosquitto (openedge-net on-prem and on a VPS, the project's default
// network on an edge box or under Coolify).
//
// In order: DRIVER_NETWORK when set; else the network the manager itself is on,
// which in every compose file is the broker's; else the old lookup by name.
// Note: Docker API calls are thread-safe, no lock needed here
func (m *Manager) ensureNetwork() error {
	if name := os.Getenv("DRIVER_NETWORK"); name != "" {
		nw, err := m.dockerClient.NetworkInspect(m.ctx, name, network.InspectOptions{})
		if err != nil {
			return fmt.Errorf("DRIVER_NETWORK %q: %w", name, err)
		}
		m.networkID = nw.ID
		log.Printf("[DRIVER-MANAGER] Drivers join network %s (DRIVER_NETWORK)", nw.Name)
		return nil
	}
	if host, err := os.Hostname(); err == nil {
		if self, err := m.dockerClient.ContainerInspect(m.ctx, host); err == nil && self.NetworkSettings != nil {
			if id, name, ok := pickDriverNetwork(self.NetworkSettings.Networks); ok {
				m.networkID = id
				log.Printf("[DRIVER-MANAGER] Drivers join network %s (the manager's own)", name)
				return nil
			}
		}
	}

	// Try to find existing network
	networks, err := m.dockerClient.NetworkList(m.ctx, network.ListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list networks: %w", err)
	}

	for _, nw := range networks {
		if nw.Name == dockerNetworkName || strings.HasSuffix(nw.Name, "_"+dockerNetworkName) {
			m.networkID = nw.ID
			log.Printf("[DRIVER-MANAGER] Found existing Docker network: %s (ID: %s)", nw.Name, nw.ID)
			return nil
		}
	}

	// Create network if not found
	log.Printf("[DRIVER-MANAGER] Creating Docker network: %s", dockerNetworkName)
	networkResp, err := m.dockerClient.NetworkCreate(m.ctx, dockerNetworkName, network.CreateOptions{
		Driver: "bridge",
		IPAM: &network.IPAM{
			Config: []network.IPAMConfig{
				{Subnet: "172.20.0.0/16"},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("failed to create network: %w", err)
	}

	m.networkID = networkResp.ID
	log.Printf("[DRIVER-MANAGER] Created Docker network: %s (ID: %s)", dockerNetworkName, m.networkID)
	return nil
}

// pickDriverNetwork chooses, among the networks the manager is attached to, the
// one to start drivers on: openedge-net when it is there (on-prem and VPS also
// attach other networks), else the first by name. host and none carry no
// container-to-container traffic and are never chosen.
func pickDriverNetwork(nets map[string]*network.EndpointSettings) (id, name string, ok bool) {
	names := make([]string, 0, len(nets))
	for n, ep := range nets {
		if n == "host" || n == "none" || ep == nil || ep.NetworkID == "" {
			continue
		}
		if n == "openedge-net" || strings.HasSuffix(n, "_openedge-net") {
			return ep.NetworkID, n, true
		}
		names = append(names, n)
	}
	if len(names) == 0 {
		return "", "", false
	}
	sort.Strings(names)
	return nets[names[0]].NetworkID, names[0], true
}

// pullImageWithRetry pulls a Docker image with retry logic and exponential backoff
func (m *Manager) pullImageWithRetry(imageName string) error {
	log.Printf("[DRIVER-MANAGER] Checking image: %s", imageName)

	// Check if image exists locally
	_, _, err := m.dockerClient.ImageInspectWithRaw(m.ctx, imageName)
	if err == nil {
		log.Printf("[DRIVER-MANAGER] Image %s exists locally", imageName)
		return m.verifyLocalImage(m.ctx, imageName)
	}

	log.Printf("[DRIVER-MANAGER] Image %s not found locally, starting pull...", imageName)

	// Retry with exponential backoff
	for attempt := 0; attempt < maxPullRetries; attempt++ {
		if attempt > 0 {
			backoff := calculateBackoff(retryBaseDelay, attempt, retryMaxDelay)
			log.Printf("[DRIVER-MANAGER] Pull attempt %d/%d failed, retrying in %v", attempt+1, maxPullRetries, backoff)
			time.Sleep(backoff)
		}

		// Create pull context with timeout
		pullCtx, pullCancel := context.WithTimeout(m.ctx, imagePullTimeout)

		reader, err := m.dockerClient.ImagePull(pullCtx, imageName, image.PullOptions{})
		if err != nil {
			pullCancel()
			if attempt == maxPullRetries-1 {
				return fmt.Errorf("%s: failed to pull image after %d attempts: %w", ErrCodeImagePull, maxPullRetries, err)
			}
			continue
		}

		// Read pull output to completion and log progress
		defer reader.Close()
		defer pullCancel()

		decoder := json.NewDecoder(reader)
		pullProgress := 0
		var streamErr error
		for {
			var progress map[string]interface{}
			if err := decoder.Decode(&progress); err != nil {
				if err != io.EOF {
					// A persistent decode error (dropped registry connection,
					// expired pullCtx) repeats forever — retrying the Decode
					// here busy-loops at 100% CPU and wedges syncGateways.
					streamErr = err
				}
				break
			}

			// Log progress if available
			if status, ok := progress["status"].(string); ok && status != "" {
				if id, ok := progress["id"].(string); ok {
					log.Printf("[DRIVER-MANAGER] Pulling %s: %s", id, status)
				}
			}

			// Extract progress percentage
			if progressDetail, ok := progress["progressDetail"].(map[string]interface{}); ok {
				if current, ok := progressDetail["current"].(float64); ok {
					if total, ok := progressDetail["total"].(float64); ok && total > 0 {
						newProgress := int((current / total) * 100)
						if newProgress > pullProgress {
							pullProgress = newProgress
							if pullProgress%20 == 0 { // Log every 20%
								log.Printf("[DRIVER-MANAGER] Pull progress: %d%%", pullProgress)
							}
						}
					}
				}
			}
		}

		if streamErr != nil {
			log.Printf("[DRIVER-MANAGER] Pull stream error for %s (attempt %d/%d): %v", imageName, attempt+1, maxPullRetries, streamErr)
			continue
		}

		log.Printf("[DRIVER-MANAGER] Successfully pulled image %s", imageName)
		// OPENEDGE_VERIFY_SIGNATURES=true: nothing runs that the release
		// workflow did not sign (signature.go).
		return m.verifyLocalImage(m.ctx, imageName)
	}

	return fmt.Errorf("%s: failed to pull image after %d attempts", ErrCodeImagePull, maxPullRetries)
}

// calculateBackoff calculates exponential backoff with jitter
func calculateBackoff(baseDelay time.Duration, attempt int, maxDelay time.Duration) time.Duration {
	backoff := baseDelay * time.Duration(1<<uint(attempt))
	if backoff > maxDelay {
		backoff = maxDelay
	}
	return backoff
}

// publishGatewayStatus publishes gateway status to MQTT
func (m *Manager) publishGatewayStatus(gatewayID int, status string, errorMsg string) {
	statusObj := GatewayStatus{
		GatewayID: gatewayID,
		Status:    status,
		Timestamp: time.Now().UnixMilli(),
	}

	if errorMsg != "" {
		statusObj.Error = errorMsg
	}

	// Get driver type if available
	if state, exists := m.gatewayStates[gatewayID]; exists {
		statusObj.DriverType = state.Gateway.DriverType
		statusObj.ContainerID = state.ContainerID
	}

	topic := topics.Health(m.orgID, gatewayID)
	_ = m.mqttClient.PublishWithQoS(topic, statusObj, 1, true) // retained
}

// driverServices maps a gateway's driver type to the service that implements
// it. The service name is both the directory under services/ and the suffix of
// the image the release publishes (ghcr.io/<owner>/openedge-<service>), which
// internal/handlers/edge_images_test.go checks against build.yml.
var driverServices = map[string]string{
	"S7":          "driver-s7",
	"MODBUS_TCP":  "driver-modbus",
	"REDIS":       "driver-redis",
	"MQTT":        "driver-mqtt",
	"OPC_UA":      "driver-opcua",
	"LORAWAN":     "driver-lorawan",
	"BACNET_IP":   "driver-bacnet",
	"KNX_IP":      "driver-knx",
	"MBUS":        "driver-mbus",
	"SNMP":        "driver-snmp",
	"ETHERNET_IP": "driver-enip",
	"WMBUS":       "driver-wmbus",
	"IEC_104":     "driver-iec104",
	"DNP3":        "driver-dnp3",
}

// calculatedDriverType is internal/calc.DriverType: a gateway of calculated
// tags, which no container polls.
const calculatedDriverType = "CALCULATED"

// imageNameForDriver returns the Docker image for a driver type, or "" if unknown.
//
// Two places run this, and they find their images in different ways.
//
// On the server, `make start` builds every driver locally under the names
// docker-compose.yml gives them (industrial-driver-*:latest). Nothing is
// pulled, so no registry is consulted.
//
// An edge box has no source and builds nothing: its images must come from the
// registry. It used to ask for exactly these local names, and a name with no
// registry in it resolves to Docker Hub, where no such image exists — so every
// driver a box was asked to start failed to pull. The installer now gives the
// box DRIVER_IMAGE_REGISTRY and DRIVER_IMAGE_TAG, and with them set the image is
// the published one, at the version of the platform that generated the box.
func (m *Manager) imageNameForDriver(driverType string) string {
	service, ok := driverServices[driverType]
	if !ok {
		return ""
	}
	return driverImage(service, os.Getenv("DRIVER_IMAGE_REGISTRY"), os.Getenv("DRIVER_IMAGE_TAG"))
}

// driverImage builds the image reference for a driver service: the locally
// built name with no registry, the published one with a registry.
func driverImage(service, registry, tag string) string {
	if registry == "" {
		return "industrial-" + service + ":latest"
	}
	if tag == "" {
		tag = "latest"
	}
	return registry + service + ":" + tag
}

// startGatewayContainer starts a driver container for a gateway.
// The caller must hold m.mu. Image must already be cached (call pullImageWithRetry first).
func (m *Manager) startGatewayContainer(gateway models.Gateway) error {
	log.Printf("[DRIVER-MANAGER] Starting container for gateway %d (%s, type: %s)", gateway.ID, gateway.Name, gateway.DriverType)

	// Determine driver image and service name based on driver type
	imageName := m.imageNameForDriver(gateway.DriverType)
	var containerNamePrefix string
	switch gateway.DriverType {
	case "S7":
		containerNamePrefix = "driver-s7"
	case "MODBUS_TCP":
		containerNamePrefix = "driver-modbus"
	case "REDIS":
		containerNamePrefix = "driver-redis"
	case "MQTT":
		containerNamePrefix = "driver-mqtt"
	case "OPC_UA":
		containerNamePrefix = "driver-opcua"
	case "LORAWAN":
		containerNamePrefix = "driver-lorawan"
	case "BACNET_IP":
		containerNamePrefix = "driver-bacnet"
	case "KNX_IP":
		containerNamePrefix = "driver-knx"
	case "MBUS":
		containerNamePrefix = "driver-mbus"
	case "SNMP":
		containerNamePrefix = "driver-snmp"
	case "ETHERNET_IP":
		containerNamePrefix = "driver-enip"
	case "WMBUS":
		containerNamePrefix = "driver-wmbus"
	case "IEC_104":
		containerNamePrefix = "driver-iec104"
	case "DNP3":
		containerNamePrefix = "driver-dnp3"
	default:
		return fmt.Errorf("unsupported driver type: %s", gateway.DriverType)
	}

	containerName := fmt.Sprintf("%s-%d", containerNamePrefix, gateway.ID)

	// 1. Ensure network exists
	if err := m.ensureNetwork(); err != nil {
		return fmt.Errorf("network verification failed: %w", err)
	}

	// 2. Pass hostnames through (never bake resolved IPs).
	// Docker's embedded DNS always resolves the current container IP,
	// so drivers survive postgres/mosquitto recreates. Baking the IP
	// (resolveHostname) froze the address at spawn time: after a DB
	// recreate the 88 drivers crash-looped forever on the stale IP.
	dbHost := getEnv("DB_HOST", "postgres")
	mqttHost := getEnv("MQTT_HOST", "mosquitto")
	dbPort, mqttPort := getEnv("DB_PORT", "5432"), getEnv("MQTT_PORT", "1883")
	hostNet := usesHostNetwork(&gateway)
	networkID := m.networkID
	if hostNet {
		// See hostnet.go: Docker's names do not resolve from the host network.
		dbHost, dbPort, mqttHost, mqttPort = hostNetworkEndpoints()
		networkID = "host"
	}

	// 4. Resolve resource limits for this driver type
	resources := driverResourceLimits[gateway.DriverType]

	// 5. Create container config
	// The driver's MQTT login and organization: the organization's own login
	// when DRIVER_MQTT_CREDENTIALS=organization (see mqtt_credentials.go).
	mqttUser, mqttPass, driverOrg := driverMQTTLogin(context.Background(), m.database,
		getEnv("DRIVER_MQTT_CREDENTIALS", credsPlatform), gateway.ID,
		getEnv("MQTT_USERNAME", ""), getEnv("MQTT_PASSWORD", ""), m.orgID)

	dbUser, dbPassword, err := m.driverDBLogin(m.ctx)
	if err != nil {
		return fmt.Errorf("the drivers' database login: %w", err)
	}

	env := []string{
		fmt.Sprintf("GATEWAY_ID=%d", gateway.ID),
		fmt.Sprintf("DB_HOST=%s", dbHost),
		fmt.Sprintf("DB_PORT=%s", dbPort),
		fmt.Sprintf("DB_USER=%s", dbUser),
		fmt.Sprintf("DB_PASSWORD=%s", dbPassword),
		fmt.Sprintf("DB_NAME=%s", getEnv("DB_NAME", "industrial_edge")),
		fmt.Sprintf("MQTT_HOST=%s", mqttHost),
		fmt.Sprintf("MQTT_PORT=%s", mqttPort),
		// The broker requires authentication. The database credentials above
		// were forwarded and these were not, so a spawned driver reached the
		// broker as an anonymous client and was refused on every attempt — the
		// container stayed up, the gateway showed as running, and no field
		// value ever arrived.
		fmt.Sprintf("MQTT_USERNAME=%s", mqttUser),
		fmt.Sprintf("MQTT_PASSWORD=%s", mqttPass),
		// Sparkplug B on every driver unless the platform turns it off
		// (internal/sparkplug, docs/adr/0002-sparkplug-on-every-driver.md).
		"SPARKPLUG_ENABLED=" + getEnv("SPARKPLUG_ENABLED", "true"),
		// The organization, so a driver can publish its health on a topic that
		// carries it. Without this the driver falls back to the old shape,
		// which every tenant's broker credentials could read and write.
		fmt.Sprintf("ORG_ID=%d", driverOrg),
		"TZ=" + getEnv("TZ", "Europe/Rome"),
	}
	// Its device's password and nobody else's: ENCRYPTION_KEY stays here.
	if key := crypto.GatewayKey(gateway.ID); key != "" {
		env = append(env, "GATEWAY_KEY="+key)
	}
	// A driver's pool is small by default (db.ForDriver); a site that needs
	// otherwise sets it once here for every driver.
	if v := getEnv("DRIVER_DB_MAX_OPEN_CONNS", ""); v != "" {
		env = append(env, "DB_MAX_OPEN_CONNS="+v)
	}
	// The same for how much a driver keeps on disk while the broker is away.
	if v := getEnv("SPOOL_MAX_BYTES", ""); v != "" {
		env = append(env, "SPOOL_MAX_BYTES="+v)
	}

	containerConfig := &container.Config{
		Image: imageName,
		Env:   env,
	}

	hostConfig := &container.HostConfig{
		RestartPolicy: container.RestartPolicy{
			Name: "always",
		},
		LogConfig: container.LogConfig{
			Type: "json-file",
			Config: map[string]string{
				"max-size": "10m",
				"max-file": "3",
				// The container's name in each log line: monitoring/config.alloy.
				"tag": "{{.Name}}",
			},
		},
		Resources: container.Resources{
			NanoCPUs: resources.CPU,
			Memory:   resources.Memory,
		},
		NetworkMode: container.NetworkMode(m.networkID),
		ExtraHosts:  []string{"host.docker.internal:host-gateway"},
		Mounts:      []mount.Mount{spoolMount(gateway.ID)},
	}
	unprivileged(hostConfig)
	if hostNet {
		hostConfig.NetworkMode = "host"
		hostConfig.ExtraHosts = nil
	}
	if dev := serialDevice(&gateway); dev != "" {
		// The port, and the group that may open it (dialout, 20 on Debian
		// and Alpine alike): the driver runs as a user, not root.
		hostConfig.Devices = []container.DeviceMapping{{PathOnHost: dev, PathInContainer: dev, CgroupPermissions: "rwm"}}
		hostConfig.GroupAdd = []string{"20"}
	}

	// 6. Adopt an already-running container instead of force-recreating it.
	// After a driver-manager restart the state map is empty; without this
	// check every healthy driver gets killed and recreated, causing a
	// fleet-wide data gap on every manager restart.
	// Context-bounded like every other docker call made under m.mu — a hung
	// dockerd must not wedge the manager holding the global lock.
	adoptCtx, adoptCancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer adoptCancel()
	if inspect, err := m.dockerClient.ContainerInspect(adoptCtx, containerName); err == nil {
		// Kept only if it is what this manager would create now (image,
		// network, environment): see adoptMismatch.
		why := adoptMismatch(&inspect, imageName, networkID, env)
		if why == "" && !hasSpool(&inspect, gateway.ID) {
			why = "no volume for its spool"
		}
		if why == "" {
			m.gatewayStates[gateway.ID] = &GatewayState{
				Gateway:     gateway,
				ContainerID: inspect.ID,
				Running:     true,
			}
			m.publishGatewayStatus(gateway.ID, "online", "")
			log.Printf("[DRIVER-MANAGER] ✓ Adopted running container for gateway %d (%s)", gateway.ID, containerName)
			return nil
		}
		// Exists but out of date: remove and recreate below.
		log.Printf("[DRIVER-MANAGER] Recreating container for gateway %d (%s): %s", gateway.ID, containerName, why)
		_ = m.dockerClient.ContainerRemove(adoptCtx, containerName, container.RemoveOptions{Force: true})
	}

	// 7. Create container
	createCtx, createCancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer createCancel()

	resp, err := m.dockerClient.ContainerCreate(createCtx, containerConfig, hostConfig, nil, nil, containerName)
	if err != nil {
		errMsg := fmt.Sprintf("%s: failed to create container: %v", ErrCodeContainerCreate, err)
		m.publishGatewayStatus(gateway.ID, "error", errMsg)
		return fmt.Errorf("failed to create container: %w", err)
	}

	// 8. Start container
	startCtx, startCancel := context.WithTimeout(m.ctx, containerStartTimeout)
	defer startCancel()

	if err := m.dockerClient.ContainerStart(startCtx, resp.ID, container.StartOptions{}); err != nil {
		// Clean up created container if start fails
		_ = m.dockerClient.ContainerRemove(m.ctx, resp.ID, container.RemoveOptions{})
		errMsg := fmt.Sprintf("%s: failed to start container: %v", ErrCodeContainerStart, err)
		m.publishGatewayStatus(gateway.ID, "error", errMsg)
		return fmt.Errorf("failed to start container: %w", err)
	}

	// 9. Update state
	m.gatewayStates[gateway.ID] = &GatewayState{
		Gateway:           gateway,
		ContainerID:       resp.ID,
		Running:           true,
		ConsecutiveErrors: 0,
		LastError:         "",
	}

	// 10. Publish online status
	m.publishGatewayStatus(gateway.ID, "online", "")

	log.Printf("[DRIVER-MANAGER] ✓ Started container for gateway %d (%s, type: %s, container: %s)",
		gateway.ID, gateway.Name, gateway.DriverType, containerName)

	return nil
}

// activeForDrivers reports whether this server runs the drivers: always,
// unless it is the standby of an active/standby pair. Becoming the standby
// stops the drivers it ran; becoming active again starts them on this sync.
func (m *Manager) activeForDrivers() bool {
	if m.node == nil || !m.node.Enabled() {
		return true
	}
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	defer cancel()
	role, err := m.node.Role(ctx)
	if role != m.role {
		log.Printf("[DRIVER-MANAGER] HA %s: this server (%s) is %s%s", m.node.Mode, m.node.Name, role, errSuffix(err))
	}
	m.role = role
	if role == cluster.Active {
		return true
	}
	m.mu.RLock()
	running := 0
	for _, st := range m.gatewayStates {
		if st.Running {
			running++
		}
	}
	m.mu.RUnlock()
	if running > 0 {
		log.Printf("[DRIVER-MANAGER] standby: stopping %d drivers (the active server runs them)", running)
		m.stopAllContainers()
		m.mu.Lock()
		m.gatewayStates = make(map[int]*GatewayState)
		m.mu.Unlock()
	}
	// Docker restarts "always" containers when this host boots, whatever
	// the manager thinks: those are stopped too, found by name.
	m.stopStrayDrivers()
	return false
}

// strayDriverName is a driver container's name: driver-<kind>-<gateway id>.
var strayDriverName = regexp.MustCompile(`^/?driver-[a-z0-9]+-[0-9]+$`)

func (m *Manager) stopStrayDrivers() {
	if m.dockerClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()
	list, err := m.dockerClient.ContainerList(ctx, container.ListOptions{Filters: filters.NewArgs(filters.Arg("name", "driver-"))})
	if err != nil {
		log.Printf("[DRIVER-MANAGER] standby: listing containers: %v", err)
		return
	}
	for i := range list {
		c := &list[i]
		for _, name := range c.Names {
			if strayDriverName.MatchString(name) && c.State == "running" {
				log.Printf("[DRIVER-MANAGER] standby: stopping %s", name)
				timeout := int(containerStopTimeout.Seconds())
				_ = m.dockerClient.ContainerStop(ctx, c.ID, container.StopOptions{Timeout: &timeout})
			}
		}
	}
}

func errSuffix(err error) string {
	if err != nil {
		return " (" + err.Error() + ")"
	}
	return ""
}

// syncGateways synchronizes container states with database gateway states
func (m *Manager) syncGateways() error {
	if !m.activeForDrivers() {
		return nil
	}
	// Load all gateways from database
	// The organization and the assigned box come along because, on the server,
	// they decide whether this driver-manager polls the gateway at all. LEFT
	// JOINs: a gateway whose area is missing is still one the manager has to
	// know about, if only to stop its container.
	query := `
		SELECT g.id, g.area_id, g.name, g.driver_type, g.connection_config, g.scan_rate_ms, g.enabled,
		       COALESCE(s.org_id, 0), g.edge_agent_id, COALESCE(g.health_status, '')
		FROM gateways g
		LEFT JOIN areas a ON a.id = g.area_id
		LEFT JOIN sites s ON s.id = a.site_id
	`

	rows, err := m.database.Query(query)
	if err != nil {
		m.consecutiveErrors++
		return fmt.Errorf("%s: failed to query gateways: %w", ErrCodeDBQuery, err)
	}
	defer rows.Close()

	var gateways []models.Gateway
	orgs := map[int]int{}
	health := map[int]string{} // what core-api last heard of each
	known := map[int]bool{}    // every gateway there is, whoever polls it
	for rows.Next() {
		var g models.Gateway
		var connConfigBytes []byte
		var orgOf int
		var agent sql.NullInt64
		var heard string

		err := rows.Scan(
			&g.ID,
			&g.AreaID,
			&g.Name,
			&g.DriverType,
			&connConfigBytes,
			&g.ScanRateMs,
			&g.Enabled,
			&orgOf,
			&agent,
			&heard,
		)
		if err != nil {
			return fmt.Errorf("failed to scan gateway: %w", err)
		}
		known[g.ID] = true
		health[g.ID] = heard
		// The gateways of calculated tags have no driver: engine-historian
		// evaluates them (internal/calc). Left out here they are never started,
		// never reported in error, and stopped if an older version started one.
		if g.DriverType == calculatedDriverType {
			continue
		}
		// Read for the few settings that decide how the container is made
		// (usesHostNetwork); the driver reads the rest itself.
		_ = json.Unmarshal(connConfigBytes, &g.ConnectionConfig)
		if agent.Valid {
			a := int(agent.Int64)
			g.EdgeAgentID = &a
		}
		orgs[g.ID] = orgOf

		gateways = append(gateways, g)
	}
	if err := rows.Err(); err != nil {
		// A list cut short would stop the drivers of the gateways it lacks.
		m.consecutiveErrors++
		return fmt.Errorf("%s: failed to read gateways: %w", ErrCodeDBQuery, err)
	}

	// On the server, poll only what no box is responsible for. A gateway that
	// has just been given to a box drops out of this list, and the cleanup at
	// the end of this function stops its container exactly as if the gateway
	// had been deleted: from here on the box polls it, and a second poller
	// would put every value in history twice — or, for a PLC the server cannot
	// reach, raise communication-loss alarms about a machine that is fine.
	if !m.onBox {
		owned, ownErr := m.serverOwned(gateways, orgs)
		if ownErr != nil {
			// Not knowing which gateways belong to a box, polling all of them
			// could double every reading; polling none would stop the plant.
			// Keep the containers as they are until the boxes can be read.
			m.consecutiveErrors++
			return fmt.Errorf("%s: reading the boxes: %w", ErrCodeDBQuery, ownErr)
		}
		gateways = owned
		// Tell the platform the server polls. Without it, a gateway given to
		// no box looks polled by nobody on a cloud server — and on this one it
		// is ours. A failure here costs only that indication.
		if markErr := edgesync.MarkServerPolling(m.ctx, m.database, time.Now()); markErr != nil {
			log.Printf("[DRIVER-MANAGER] recording that the server polls: %v", markErr)
		}
	}

	// Pre-pull images for enabled gateways BEFORE acquiring the lock.
	// Docker image pulls can take minutes; holding the mutex during that time
	// would block OTA commands and other concurrent operations.
	// docker pull is idempotent — returns instantly when image is already cached.
	for _, gw := range gateways {
		if gw.Enabled {
			if img := m.imageNameForDriver(gw.DriverType); img != "" {
				m.pullMu.Lock()
				fail, cooling := m.pullFailures[img]
				m.pullMu.Unlock()
				if cooling && time.Now().Before(fail.nextTry) {
					continue // image in cooldown after repeated pull failures
				}
				if err := m.pullImageWithRetry(img); err != nil {
					log.Printf("[DRIVER-MANAGER] Pre-pull failed for gateway %d (%s): %v", gw.ID, gw.DriverType, err)
					m.pullMu.Lock()
					fail.failures++
					fail.nextTry = time.Now().Add(failureCooldown(fail.failures))
					m.pullFailures[img] = fail
					m.pullMu.Unlock()
				} else {
					m.pullMu.Lock()
					delete(m.pullFailures, img)
					m.pullMu.Unlock()
				}
			}
		}
	}

	// Sync each gateway
	m.mu.Lock()
	defer m.mu.Unlock()

	// Track which gateway IDs we've processed
	processedIDs := make(map[int]bool)

	for _, gateway := range gateways {
		processedIDs[gateway.ID] = true

		state, exists := m.gatewayStates[gateway.ID]

		// A container made on the other network cannot be kept: the setting
		// that chose it changed.
		if exists && state.Running && (usesHostNetwork(&state.Gateway) != usesHostNetwork(&gateway) ||
			serialDevice(&state.Gateway) != serialDevice(&gateway)) {
			log.Printf("[DRIVER-MANAGER] Gateway %d changed network mode, recreating its container", gateway.ID)
			if err := m.stopGatewayContainer(gateway.ID); err != nil {
				log.Printf("[DRIVER-MANAGER] ERROR: stopping gateway %d: %v", gateway.ID, err)
				continue
			}
			state, exists = m.gatewayStates[gateway.ID]
		}

		// If we think the container is running, verify it's actually running
		if exists && state.Running {
			running, err := m.isContainerRunning(state.ContainerID)
			if err != nil || !running {
				log.Printf("[DRIVER-MANAGER] Container for gateway %d is no longer running (was %s), marking for restart",
					gateway.ID, state.ContainerID)
				state.Running = false
			}
		}

		if gateway.Enabled {
			// Gateway should be running
			if !exists || !state.Running {
				// After maxStartRetries consecutive failures, back off with an
				// exponential cooldown instead of retrying every poll cycle.
				if state != nil && state.ConsecutiveErrors >= maxStartRetries &&
					time.Since(state.LastErrorTime) < failureCooldown(state.ConsecutiveErrors-maxStartRetries+1) {
					continue
				}

				// Start container (image already cached by pre-pull above)
				if err := m.startGatewayContainer(gateway); err != nil {
					log.Printf("[DRIVER-MANAGER] ERROR: Failed to start container for gateway %d (%s): %v",
						gateway.ID, gateway.Name, err)

					// Track error state (creating the entry if this gateway
					// never started, so the cooldown above can apply)
					if state == nil {
						state = &GatewayState{Gateway: gateway}
						m.gatewayStates[gateway.ID] = state
					}
					state.ConsecutiveErrors++
					state.LastError = err.Error()
					state.LastErrorTime = time.Now()

					if state.ConsecutiveErrors >= maxStartRetries {
						log.Printf("[DRIVER-MANAGER] Gateway %d exceeded max retries (%d), entering cooldown",
							gateway.ID, maxStartRetries)
						m.publishGatewayStatus(gateway.ID, "error",
							fmt.Sprintf("Exceeded max retries. Last error: %s", err.Error()))
					}
					continue
				}
			}
		} else {
			// Gateway should be stopped
			if exists && state.Running {
				// Stop container
				if err := m.stopGatewayContainer(gateway.ID); err != nil {
					log.Printf("[DRIVER-MANAGER] ERROR: Failed to stop container for gateway %d (%s): %v",
						gateway.ID, gateway.Name, err)
					continue
				}
				log.Printf("[DRIVER-MANAGER] Stopped container for gateway %d (%s)", gateway.ID, gateway.Name)
			} else if staleError(state, health[gateway.ID]) {
				m.publishGatewayStatus(gateway.ID, "offline", "")
				delete(m.gatewayStates, gateway.ID)
			}
		}
	}

	// Handle deleted gateways (not in current query results).
	// The state entry must be removed once the container is stopped —
	// stale entries get resurrected by the OTA restart/update handlers,
	// which iterate gatewayStates and restart whatever they find.
	for id, state := range m.gatewayStates {
		if processedIDs[id] {
			continue
		}
		if state.Running {
			log.Printf("[DRIVER-MANAGER] Gateway %d is no longer polled here (deleted, or handed to an edge box), stopping container", id)
			if err := m.stopGatewayContainer(id); err != nil {
				log.Printf("[DRIVER-MANAGER] ERROR: Failed to stop container for deleted gateway %d: %v", id, err)
				continue // keep the entry so the stop is retried next cycle
			}
		}
		delete(m.gatewayStates, id)
	}
	m.cleanSpools(known)

	return nil
}

// staleError reports whether a disabled gateway is still said to be in error.
// Its driver never started, so there is no container whose stop would say
// "offline", and the broker keeps the last status for good: the gateway would
// stay in error, and engine-historian would draw a gap in its tags' history
// every time it starts. state is nil when this manager never tried to start it
// (the status is from before it started, or from before a restore).
func staleError(state *GatewayState, health string) bool {
	return health == "error" || (state != nil && !state.Running && state.LastError != "")
}

// isContainerRunning checks if a container is actually running
func (m *Manager) isContainerRunning(containerID string) (bool, error) {
	inspect, err := m.dockerClient.ContainerInspect(m.ctx, containerID)
	if err != nil {
		return false, err
	}
	return inspect.State.Running, nil
}

// stopGatewayContainer stops a driver container for a gateway
func (m *Manager) stopGatewayContainer(gatewayID int) error {
	state, exists := m.gatewayStates[gatewayID]
	if !exists {
		return fmt.Errorf("no state found for gateway %d", gatewayID)
	}

	if !state.Running {
		return nil // Already stopped
	}

	// Stop container. StopOptions.Timeout is in SECONDS (int(duration) would
	// be a nanosecond count ≈ 317 years of SIGKILL grace); the context bound
	// keeps a hung dockerd from blocking the manager under m.mu forever.
	timeout := int(containerStopTimeout.Seconds())
	stopCtx, stopCancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer stopCancel()
	if err := m.dockerClient.ContainerStop(stopCtx, state.ContainerID, container.StopOptions{Timeout: &timeout}); err != nil {
		if client.IsErrNotFound(err) {
			// Container already gone (removed out-of-band): treat as stopped
			// so the state machine doesn't retry forever.
			log.Printf("[DRIVER-MANAGER] Container for gateway %d already gone, marking stopped", gatewayID)
			state.Running = false
			return nil
		}
		return fmt.Errorf("failed to stop container: %w", err)
	}

	// Remove container
	if err := m.dockerClient.ContainerRemove(m.ctx, state.ContainerID, container.RemoveOptions{}); err != nil {
		log.Printf("[DRIVER-MANAGER] WARNING: Failed to remove container %s: %v", state.ContainerID, err)
	}

	// Publish offline status
	m.publishGatewayStatus(gatewayID, "offline", "")

	// Update state
	state.Running = false

	return nil
}

// stopAllContainers stops all running containers managed by this manager
func (m *Manager) stopAllContainers() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for gatewayID, state := range m.gatewayStates {
		if state.Running {
			log.Printf("[DRIVER-MANAGER] Stopping container for gateway %d...", gatewayID)
			timeout := int(containerStopTimeout.Seconds())
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := m.dockerClient.ContainerStop(stopCtx, state.ContainerID, container.StopOptions{Timeout: &timeout}); err != nil {
				log.Printf("[DRIVER-MANAGER] ERROR: Failed to stop container %s: %v", state.ContainerID, err)
			}
			stopCancel()
		}
	}

	log.Println("[DRIVER-MANAGER] All driver containers stopped")
}

// pollLoop runs the periodic gateway polling
func (m *Manager) pollLoop() {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	log.Printf("[DRIVER-MANAGER] Starting gateway polling loop with interval: %v", pollInterval)

	for {
		select {
		case <-m.ctx.Done():
			log.Println("[DRIVER-MANAGER] Stopping gateway polling loop")
			return
		case <-ticker.C:
			if err := m.syncGateways(); err != nil {
				log.Printf("[DRIVER-MANAGER] Gateway sync failed: %v", err)
				m.consecutiveErrors++

				// If we get 3 consecutive errors, try to reconnect to DB
				if m.consecutiveErrors >= 3 {
					log.Println("[DRIVER-MANAGER] Too many consecutive errors, attempting DB reconnect...")
					if err := m.reconnectDB(); err != nil {
						log.Printf("[DRIVER-MANAGER] DB reconnect failed: %v", err)
					} else {
						log.Println("[DRIVER-MANAGER] DB reconnected successfully")
						m.consecutiveErrors = 0
					}
				}
			} else {
				m.consecutiveErrors = 0
			}
		}
	}
}

// reconnectDB closes and reopens the database connection
func (m *Manager) reconnectDB() error {
	// Close existing connection
	m.database.Close()

	// Reconnect
	database, err := db.Connect(m.dbCfg)
	if err != nil {
		return err
	}
	m.database = database
	return nil
}

// startOTASubscriber subscribes to sys/update/# and sys/restart/# via a dedicated
// MQTT connection. When a message arrives, it pulls the new image (OTA) or
// restarts all managed containers (restart).
func (m *Manager) startOTASubscriber(mqttHost string, mqttPort int) {
	broker := fmt.Sprintf("tcp://%s:%d", mqttHost, mqttPort)
	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID("driver-manager-ota").
		SetUsername(getEnv("MQTT_USERNAME", "")).
		SetPassword(getEnv("MQTT_PASSWORD", "")).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(5 * time.Second).
		SetOnConnectHandler(func(c mqtt.Client) {
			log.Println("[OTA] Connected to MQTT broker, subscribing to sys/update/# and sys/restart/#")
			c.Subscribe("sys/update/#", 1, m.handleOTAUpdate)
			c.Subscribe("sys/restart/#", 1, m.handleOTARestart)
		})

	client := mqtt.NewClient(opts)
	if tok := client.Connect(); tok.Wait() && tok.Error() != nil {
		log.Printf("[OTA] Initial MQTT connect failed (will retry): %v", tok.Error())
	}

	// Block until the manager context is cancelled
	<-m.ctx.Done()
	client.Disconnect(500)
}

// handleOTAUpdate processes sys/update/{org_id}: pulls the new image and
// recreates every running driver container.
func (m *Manager) handleOTAUpdate(_ mqtt.Client, msg mqtt.Message) {
	if !commandIsForThisBox(msg.Topic(), m.orgID) {
		log.Printf("[OTA] update on %s is not addressed to this box — ignored", msg.Topic())
		return
	}

	var payload struct {
		Version string `json:"version"`
		Image   string `json:"image"`
	}
	if err := json.Unmarshal(msg.Payload(), &payload); err != nil {
		log.Printf("[OTA] Bad update payload: %v", err)
		return
	}
	if payload.Image == "" || payload.Version == "" {
		log.Printf("[OTA] Update message missing image or version")
		return
	}
	log.Printf("[OTA] Received OTA update command: image=%s version=%s", payload.Image, payload.Version)

	// The MQTT OTA path has no checksum/signature (unlike the HTTP update
	// poller, which verifies SHA256 — prefer that mechanism). Any client
	// with broker credentials can publish here, so restrict pulls to the
	// deployment's own registry namespace.
	allowedPrefix := getEnv("OTA_IMAGE_PREFIX", "ghcr.io/inferis995/")
	if !strings.HasPrefix(payload.Image, allowedPrefix) {
		log.Printf("[OTA] REJECTED update: image %q outside allowed prefix %q (set OTA_IMAGE_PREFIX to change)", payload.Image, allowedPrefix)
		return
	}

	// Pull the new image
	pullCtx, cancel := context.WithTimeout(m.ctx, imagePullTimeout)
	defer cancel()

	reader, err := m.dockerClient.ImagePull(pullCtx, payload.Image, image.PullOptions{})
	if err != nil {
		log.Printf("[OTA] Image pull failed: %v", err)
		return
	}
	io.Copy(io.Discard, reader)
	reader.Close()
	log.Printf("[OTA] Pulled image %s", payload.Image)

	// With OPENEDGE_VERIFY_SIGNATURES=true an OTA image must carry the
	// release workflow's signature: the prefix check above only says where
	// an image comes from, not who built it (signature.go).
	if err := m.verifyLocalImage(pullCtx, payload.Image); err != nil {
		log.Printf("[OTA] REJECTED update: %v", err)
		return
	}

	// Restart only gateways that are actually running and still enabled —
	// stale/disabled entries must not be resurrected by an OTA command.
	m.mu.Lock()
	gateways := make([]models.Gateway, 0, len(m.gatewayStates))
	for _, state := range m.gatewayStates {
		if state.Running && state.Gateway.Enabled {
			gateways = append(gateways, state.Gateway)
		}
	}
	m.mu.Unlock()

	for _, gw := range gateways {
		log.Printf("[OTA] Restarting container for gateway %d after OTA", gw.ID)
		m.mu.Lock()
		_ = m.stopGatewayContainer(gw.ID)
		m.mu.Unlock()
		m.mu.Lock()
		if err := m.startGatewayContainer(gw); err != nil {
			log.Printf("[OTA] Failed to restart gateway %d: %v", gw.ID, err)
		}
		m.mu.Unlock()
	}
	log.Printf("[OTA] OTA update complete for %d gateways", len(gateways))
}

// handleOTARestart processes sys/restart/{org_id}: bounces all running containers.
func (m *Manager) handleOTARestart(_ mqtt.Client, msg mqtt.Message) {
	log.Printf("[OTA] Received restart command (topic: %s)", msg.Topic())

	if !commandIsForThisBox(msg.Topic(), m.orgID) {
		log.Printf("[OTA] restart on %s is not addressed to this box — ignored", msg.Topic())
		return
	}

	m.mu.Lock()
	gateways := make([]models.Gateway, 0, len(m.gatewayStates))
	for _, state := range m.gatewayStates {
		if state.Running && state.Gateway.Enabled {
			gateways = append(gateways, state.Gateway)
		}
	}
	m.mu.Unlock()

	for _, gw := range gateways {
		log.Printf("[OTA] Restarting gateway %d on restart command", gw.ID)
		m.mu.Lock()
		_ = m.stopGatewayContainer(gw.ID)
		_ = m.startGatewayContainer(gw)
		m.mu.Unlock()
	}
	log.Printf("[OTA] Restart complete for %d gateways", len(gateways))
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		var intVal int
		if _, err := fmt.Sscanf(value, "%d", &intVal); err == nil {
			return intVal
		}
	}
	return defaultValue
}

// ─── OTA update poller ────────────────────────────────────────────────────────

// runUpdatePoller polls /api/edge/update-check every 5 minutes. When an
// approved update is found it delegates the actual apply to checkAndApplyUpdate.
func runUpdatePoller(ctx context.Context, orgIDStr, currentVersion, apiURL, apiToken string) {
	if apiURL == "" || apiToken == "" {
		log.Println("[UPDATE-POLL] CORE_API_URL or CORE_API_TOKEN not set — update polling disabled")
		return
	}
	orgID, err := strconv.Atoi(orgIDStr)
	if err != nil || orgID <= 0 {
		log.Printf("[UPDATE-POLL] Invalid ORG_ID %q — update polling disabled", orgIDStr)
		return
	}

	log.Printf("[UPDATE-POLL] Starting — org=%d current_version=%s endpoint=%s", orgID, currentVersion, apiURL)

	// Run once immediately, then on every tick.
	checkAndApplyUpdate(orgID, currentVersion, apiURL, apiToken)

	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("[UPDATE-POLL] Stopped")
			return
		case <-ticker.C:
			checkAndApplyUpdate(orgID, currentVersion, apiURL, apiToken)
		}
	}
}

// unreportedFailure is an update that failed and the platform does not know
// yet. Until it does it goes on offering the release, and applying it again
// restarts the drivers at every poll.
var unreportedFailure struct {
	releaseID int
	message   string
}

func reportFailure(httpClient *http.Client, apiURL, apiToken string, orgID, releaseID int, message string) {
	unreportedFailure.releaseID, unreportedFailure.message = releaseID, message
	if postUpdateStatus(httpClient, apiURL, apiToken, orgID, releaseID, "failed", message) {
		unreportedFailure.releaseID = 0
	}
}

// checkAndApplyUpdate fetches update info and, if an approved update is waiting,
// downloads it, verifies SHA256, applies it, and reports the result back.
func checkAndApplyUpdate(orgID int, currentVersion, apiURL, apiToken string) {
	httpClient := &http.Client{Timeout: 30 * time.Second}
	if unreportedFailure.releaseID != 0 {
		reportFailure(httpClient, apiURL, apiToken, orgID, unreportedFailure.releaseID, unreportedFailure.message)
		if unreportedFailure.releaseID != 0 {
			return
		}
	}

	// 1. Poll update-check endpoint.
	checkURL := fmt.Sprintf("%s/api/edge/update-check?org_id=%d&current_version=%s",
		apiURL, orgID, currentVersion)
	req, err := http.NewRequest("GET", checkURL, nil)
	if err != nil {
		log.Printf("[UPDATE-POLL] Failed to build check request: %v", err)
		return
	}
	req.Header.Set("X-API-Key", apiToken)

	resp, err := httpClient.Do(req)
	if err != nil {
		log.Printf("[UPDATE-POLL] Check request failed: %v", err)
		return
	}
	defer resp.Body.Close()

	var checkResp struct {
		UpdateAvailable bool   `json:"update_available"`
		ReleaseID       *int   `json:"release_id"`
		Version         string `json:"version"`
		ArtifactURL     string `json:"artifact_url"`
		SHA256          string `json:"sha256"`
		Approved        bool   `json:"approved"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&checkResp); err != nil {
		log.Printf("[UPDATE-POLL] Failed to decode check response: %v", err)
		return
	}

	if !checkResp.UpdateAvailable || !checkResp.Approved || checkResp.ReleaseID == nil {
		return // nothing to do
	}
	if checkResp.ArtifactURL == "" || checkResp.SHA256 == "" {
		log.Printf("[UPDATE-POLL] Missing artifact_url or sha256 in response")
		return
	}

	log.Printf("[UPDATE-POLL] Approved update found: version=%s release_id=%d", checkResp.Version, *checkResp.ReleaseID)

	// 2. Download artifact. Sanitize version to prevent path traversal.
	safeVersion := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			return r
		}
		return '_'
	}, checkResp.Version)
	artifactPath := fmt.Sprintf("/tmp/edge-update-%s.tar.gz", safeVersion)
	if err := downloadFile(httpClient, checkResp.ArtifactURL, artifactPath); err != nil {
		log.Printf("[UPDATE-POLL] Download failed: %v", err)
		return
	}
	defer func() { _ = os.Remove(artifactPath) }()

	// 3. Verify SHA256 BEFORE applying (security critical).
	if err := verifySHA256(artifactPath, checkResp.SHA256); err != nil {
		log.Printf("[UPDATE-POLL] SHA256 verification failed: %v — aborting update", err)
		reportFailure(httpClient, apiURL, apiToken, orgID, *checkResp.ReleaseID, "SHA256 verification failed: "+err.Error())
		return
	}
	log.Printf("[UPDATE-POLL] SHA256 verified for %s", artifactPath)

	// 4. Report updating.
	postUpdateStatus(httpClient, apiURL, apiToken, orgID, *checkResp.ReleaseID, "updating", "")

	// 5. Apply update — execute /edge-update.sh if it exists, otherwise docker pull + restart.
	applyErr := applyUpdate(artifactPath, checkResp.Version)
	if applyErr != nil {
		// No automatic rollback exists yet: report the honest status so
		// operators know the edge is still on the previous (or a broken)
		// version, instead of a fictitious "rolled_back".
		log.Printf("[UPDATE-POLL] Apply failed: %v", applyErr)
		reportFailure(httpClient, apiURL, apiToken, orgID, *checkResp.ReleaseID, "apply failed: "+applyErr.Error())
		return
	}

	// 6. Health check.
	if err := healthCheck(apiURL); err != nil {
		log.Printf("[UPDATE-POLL] Post-update health check failed: %v", err)
		reportFailure(httpClient, apiURL, apiToken, orgID, *checkResp.ReleaseID, "health check failed after apply: "+err.Error())
		return
	}

	log.Printf("[UPDATE-POLL] Update to %s completed successfully", checkResp.Version)
	postUpdateStatus(httpClient, apiURL, apiToken, orgID, *checkResp.ReleaseID, "success", "")
}

const maxArtifactBytes = 500 * 1024 * 1024 // 500 MB hard cap — prevents disk exhaustion via OTA

// downloadFile downloads a URL to a local path.
func downloadFile(httpClient *http.Client, url, destPath string) error {
	resp, err := httpClient.Get(url)
	if err != nil {
		return fmt.Errorf("download request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}
	defer f.Close()
	if _, err := io.Copy(f, io.LimitReader(resp.Body, maxArtifactBytes)); err != nil {
		return fmt.Errorf("write file: %w", err)
	}
	return nil
}

// verifySHA256 checks that the file at path matches the expected hex digest.
func verifySHA256(path, expectedHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := fmt.Sprintf("%x", h.Sum(nil))
	if got != strings.ToLower(expectedHex) {
		return fmt.Errorf("checksum mismatch: got %s want %s", got, expectedHex)
	}
	return nil
}

// applyUpdate runs /edge-update.sh if it exists (custom update script),
// otherwise executes a docker pull + restart sequence with a 10-minute timeout.
func applyUpdate(artifactPath, version string) error {
	applyCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// If a custom update script exists, delegate to it.
	scriptPath := "/edge-update.sh"
	if _, err := os.Stat(scriptPath); err == nil {
		log.Printf("[UPDATE-POLL] Running custom update script %s", scriptPath)
		cmd := exec.CommandContext(applyCtx, scriptPath, artifactPath, version)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	// Default: load the downloaded tar.gz image archive then restart.
	log.Printf("[UPDATE-POLL] No update script found — loading image from %s", artifactPath)
	loadCmd := exec.CommandContext(applyCtx, "docker", "load", "-i", artifactPath)
	loadCmd.Stdout = os.Stdout
	loadCmd.Stderr = os.Stderr
	if err := loadCmd.Run(); err != nil {
		return fmt.Errorf("docker load failed: %w", err)
	}

	// Restart the driver-manager service container.
	restartCmd := exec.CommandContext(applyCtx, "docker", "restart", "openedge-driver-manager")
	restartCmd.Stdout = os.Stdout
	restartCmd.Stderr = os.Stderr
	return restartCmd.Run()
}

// healthCheck pings /health on the core API to confirm the system is still up.
func healthCheck(apiURL string) error {
	httpClient := &http.Client{Timeout: 15 * time.Second}
	resp, err := httpClient.Get(apiURL + "/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// runMQTTWatchdog checks MQTT connectivity every 30s and reconnects with exponential backoff.
func runMQTTWatchdog(mqttClient mqtt.Client, brokerURL, clientID string) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if !mqttClient.IsConnected() {
			log.Println("[WATCHDOG] MQTT disconnected, reconnecting...")
			for attempt, wait := 1, time.Second; attempt <= 10; attempt++ {
				token := mqttClient.Connect()
				token.Wait()
				if mqttClient.IsConnected() {
					log.Printf("[WATCHDOG] MQTT reconnected after %d attempt(s)", attempt)
					break
				}
				log.Printf("[WATCHDOG] Reconnect attempt %d failed, waiting %s", attempt, wait)
				time.Sleep(wait)
				if wait < 60*time.Second {
					wait *= 2
				}
			}
		}
	}
}

// runHeartbeat POSTs to core API every 30s.
func runHeartbeat(orgID int, apiURL, apiToken, agentVersion string) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		sendHeartbeat(orgID, apiURL, apiToken, agentVersion)
	}
}

// sendHeartbeat sends a single heartbeat POST to core API.
func sendHeartbeat(orgID int, apiURL, apiToken, agentVersion string) {
	// The organization is no longer declared here: the platform takes it from
	// the key, which is the only part of this request the box cannot forge.
	body, _ := json.Marshal(map[string]interface{}{
		"agent_version": agentVersion,
		"ts":            time.Now().Unix(),
	})
	req, err := http.NewRequest("POST", apiURL+"/api/edge/heartbeat", strings.NewReader(string(body)))
	if err != nil {
		log.Printf("[HEARTBEAT] Failed to build request: %v", err)
		return
	}
	req.Header.Set("X-API-Key", apiToken)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[HEARTBEAT] Request failed: %v", err)
		return
	}
	defer resp.Body.Close()
	log.Printf("[HEARTBEAT] org=%d status=%d", orgID, resp.StatusCode)
}

// startHealthServer starts a minimal HTTP server for Docker health checks.
func startHealthServer(port string) {
	if port == "" {
		port = "8081"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"status":"ok","ts":%d}`, time.Now().Unix())
	})
	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("[HEALTH] Health server error: %v", err)
	}
}

// postUpdateStatus sends a status update to /api/edge/update-status.
func postUpdateStatus(httpClient *http.Client, apiURL, apiToken string, orgID, releaseID int, status, errMsg string) bool {
	body, _ := json.Marshal(map[string]interface{}{
		"org_id":     orgID,
		"release_id": releaseID,
		"status":     status,
		"error_msg":  errMsg,
	})
	req, err := http.NewRequest("POST", apiURL+"/api/edge/update-status", strings.NewReader(string(body)))
	if err != nil {
		log.Printf("[UPDATE-POLL] postUpdateStatus build request: %v", err)
		return false
	}
	req.Header.Set("X-API-Key", apiToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		log.Printf("[UPDATE-POLL] postUpdateStatus request: %v", err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("[UPDATE-POLL] The platform refused the status %q of release %d: HTTP %d", status, releaseID, resp.StatusCode)
		return false
	}
	log.Printf("[UPDATE-POLL] Status reported: org=%d release=%d status=%s", orgID, releaseID, status)
	return true
}

// ─── End OTA update poller ────────────────────────────────────────────────────

// Helper function to make HTTP POST requests to MQTT bridge
func publishToMQTT(host string, port int, topic string, payload interface{}, qos byte, retained bool) error {
	url := fmt.Sprintf("http://%s:%d/mqtt/publish", host, port)

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return err
	}

	q := req.URL.Query()
	q.Set("topic", topic)
	q.Set("qos", fmt.Sprintf("%d", qos))
	q.Set("retained", fmt.Sprintf("%t", retained))
	q.Set("message", string(payloadBytes))
	req.URL.RawQuery = q.Encode()

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("MQTT publish failed with status %d", resp.StatusCode)
	}

	return nil
}

// serverOwned narrows the gateways to the ones the server polls, by the same
// rule the boxes' configuration is built with.
func (m *Manager) serverOwned(gateways []models.Gateway, orgs map[int]int) ([]models.Gateway, error) {
	boxesByOrg, err := edgesync.LoadAllBoxes(m.ctx, m.database)
	if err != nil {
		return nil, err
	}
	return ownedByServer(gateways, orgs, boxesByOrg), nil
}

// ownedByServer applies the ownership rule organization by organization. A
// gateway is judged only against the boxes of its own organization: a
// scope-all box of one tenant must not take another tenant's PLCs.
func ownedByServer(gateways []models.Gateway, orgs map[int]int, boxesByOrg map[int][]edgesync.Box) []models.Gateway {
	owned := make([]models.Gateway, 0, len(gateways))
	for i := range gateways {
		if edgesync.Owner(&gateways[i], boxesByOrg[orgs[gateways[i].ID]]) == edgesync.Server {
			owned = append(owned, gateways[i])
		}
	}
	return owned
}
