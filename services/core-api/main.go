package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	_ "github.com/ralph/industrial-edge-middleware/docs/reference/api"
	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/alarms/workflow"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/connectors"
	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/dbhealth"
	"github.com/ralph/industrial-edge-middleware/internal/equipment"
	"github.com/ralph/industrial-edge-middleware/internal/forecast"
	"github.com/ralph/industrial-edge-middleware/internal/gatewayhealth"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/netguard"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	"github.com/ralph/industrial-edge-middleware/internal/pagecursor"
	"github.com/ralph/industrial-edge-middleware/internal/push"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/scaling"
	"github.com/ralph/industrial-edge-middleware/internal/settings"
	"github.com/ralph/industrial-edge-middleware/internal/telemetry"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
	"github.com/ralph/industrial-edge-middleware/internal/utility"
	"github.com/ralph/industrial-edge-middleware/internal/version"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

// notifDispatcher fans alarm events out to email/Telegram/etc. when
// the operator has configured at least one channel. Package-level so
// handleAlarmEvent (which is a free function called from a goroutine)
// can reach it without threading it through every signature.
var notifDispatcher *notifications.Dispatcher
var influxWriter *connectors.InfluxDBConnector

// haHandler answers which server of an active/standby pair is active.
var haHandler *handlers.HAHandler

// owners checks that a live value is for the tag of its topic (its place in
// the Unified Namespace); rejectedLive counts those that were not.
var owners *uns.Directory
var rejectedLive atomic.Int64

// scalingCache maps tag_id → scaling.Config for tags that have EU scaling
// enabled. Loaded at startup and refreshed every 30 s so config changes
// from the UI take effect without a restart.
var scalingCache sync.Map // map[int]scaling.Config

func loadScalingCache(database *sql.DB) {
	rows, err := database.Query(
		`SELECT id, scaling_raw_min, scaling_raw_max, scaling_eu_min, scaling_eu_max, scaling_clamp, invert
		 FROM tags WHERE scaling_enabled = true`,
	)
	if err != nil {
		log.Printf("[scaling] cache load error: %v", err)
		return
	}
	defer rows.Close()

	// Build a temporary map, then swap into the sync.Map atomically.
	newEntries := map[int]scaling.Config{}
	for rows.Next() {
		var id int
		var cfg scaling.Config
		cfg.Enabled = true
		if err := rows.Scan(&id, &cfg.RawMin, &cfg.RawMax, &cfg.EuMin, &cfg.EuMax, &cfg.Clamp, &cfg.Invert); err != nil {
			log.Printf("[scaling] scan error: %v", err)
			continue
		}
		newEntries[id] = cfg
	}

	// Delete stale entries.
	scalingCache.Range(func(k, _ interface{}) bool {
		if _, keep := newEntries[k.(int)]; !keep {
			scalingCache.Delete(k)
		}
		return true
	})
	// Store new/updated entries.
	for id, cfg := range newEntries {
		scalingCache.Store(id, cfg)
	}
	log.Printf("[scaling] cache refreshed: %d scaled tag(s)", len(newEntries))
}

func main() {
	// `core-api --version`: the release this binary was built from
	// (docs/development/RELEASES.md), without connecting to anything.
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println(version.String())
		return
	}

	// Structured logging — LOG_FORMAT=json for production (machine-parseable),
	// default is text (human-readable for local dev).
	if os.Getenv("LOG_FORMAT") == "json" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		})))
		log.SetFlags(0) // disable timestamp prefix — slog adds it
		log.SetOutput(os.Stdout)
	}

	// Secrets stored in global_settings (MQTT broker and cloud-connector
	// passwords) are AES-GCM encrypted only when ENCRYPTION_KEY is a valid
	// 32-byte key. Without it the settings handler falls back to storing them
	// in cleartext, so say it once, loudly, at boot — otherwise an operator
	// only finds out by reading the database.
	if err := crypto.ValidateKey(); err != nil {
		slog.Warn("ENCRYPTION_KEY is not usable — credentials in global_settings will be stored UNENCRYPTED", "error", err)
	}

	// Load configuration from environment variables with defaults
	dbHost := getEnv("DB_HOST", "localhost")
	dbPort := getEnvInt("DB_PORT", 5432)
	dbUser := getEnv("DB_USER", "postgres")
	dbPass := getEnv("DB_PASSWORD", "postgres")
	dbName := getEnv("DB_NAME", "industrial_edge")

	cfg := db.Config{
		Host:     dbHost,
		Port:     dbPort,
		User:     dbUser,
		Password: dbPass,
		Database: dbName,
	}

	database, err := db.Connect(cfg)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer database.Close()
	database.SetMaxOpenConns(25)
	database.SetMaxIdleConns(10)
	database.SetConnMaxLifetime(5 * time.Minute)

	// Create the initial administrator, if there is none. Only core-api does
	// this: every service runs the migrations through Connect, so leaving the
	// bootstrap in there let whichever process started first create the account
	// — usually driver-manager, whose container has no
	// OPENEDGE_INITIAL_ADMIN_PASSWORD, so the default password was used no
	// matter what the operator configured.
	db.BootstrapAdmin(database)

	// Load EU scaling config once at startup, then refresh every 30 s.
	go func() {
		loadScalingCache(database)
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for range t.C {
			loadScalingCache(database)
		}
	}()

	// Comm_loss from the database clock (survives driver restarts): open and
	// close silence events every 5 minutes.
	alarms.StartCommLossSweep(database, 5*time.Minute, make(chan struct{}))

	// Load Redis configuration (needed before MQTT for health tracking)
	redisHost := getEnv("REDIS_HOST", "localhost")
	redisPort := getEnvInt("REDIS_PORT", 6379)
	redisPassword := getEnv("REDIS_PASSWORD", "")
	redisDB := getEnvInt("REDIS_DB", 0)

	redisCfg := redis.Config{
		Host:     redisHost,
		Port:     redisPort,
		Password: redisPassword,
		DB:       redisDB,
	}

	redisClient := redis.NewClient(redisCfg)
	if err := redisClient.Connect(); err != nil {
		slog.Warn("failed to connect to Redis — realtime queries unavailable", "error", err)
		redisClient = nil
	} else {
		slog.Info("Redis connected")
		defer func() {
			if redisClient != nil {
				redisClient.Disconnect()
			}
		}()
	}

	// Historian uses PostgreSQL (tag_history table) - no InfluxDB needed
	log.Println("Using PostgreSQL for historian storage")

	// Load MQTT configuration
	mqttHost := getEnv("MQTT_HOST", "localhost")
	mqttPort := getEnvInt("MQTT_PORT", 1883)
	mqttClientID := getEnv("MQTT_CLIENT_ID", "core-api")
	mqttUser := getEnv("MQTT_USERNAME", "")
	mqttPass := getEnv("MQTT_PASSWORD", "")

	mqttCfg := mqtt.Config{
		Host:          mqttHost,
		Port:          mqttPort,
		ClientID:      mqttClientID,
		Username:      mqttUser,
		Password:      mqttPass,
		CleanSession:  true,
		AutoReconnect: true,
		KeepAlive:     30 * time.Second,
	}

	mqttClient := mqtt.NewClient(mqttCfg)
	if err := mqttClient.Connect(); err != nil {
		slog.Warn("failed to connect to MQTT broker — reload commands unavailable", "error", err)
	} else {
		slog.Info("MQTT connected")
		defer mqttClient.Disconnect(250)

		// Subscribe to gateway health status updates
		if err := mqttClient.Subscribe(topics.HealthFilter, func(topic string, payload []byte) {
			handleGatewayHealthUpdate(topic, payload, redisClient, database)
		}); err != nil {
			slog.Error("CRITICAL: failed to subscribe to gateway health topic — edge status tracking disabled", "error", err)
		} else {
			log.Println("Subscribed to gateway health status updates")
		}

		// The Unified Namespace: values (one tag's on one worker, tags in
		// parallel, each checked to be the topic's own tag), and the write
		// requests of the logins an administrator allowed to write.
		owners = uns.NewDirectory(database)
		liveShards := newRealtimeShards(8, 10000)
		if err := mqttClient.SubscribeRetained(topics.UNSFilter, func(topic string, payload []byte, retained bool) {
			handleUNSMessage(topic, payload, retained, liveShards, redisClient, database, mqttClient)
		}); err != nil {
			slog.Error("CRITICAL: failed to subscribe to the namespace — all tag values will be lost", "error", err)
		} else {
			log.Println("Subscribed to the Unified Namespace")
		}

		// The retained part of the namespace (metadata, cleared topics)
		// follows the configuration.
		startUNSSync(database, mqttClient, redisClient)
		// The rules' actions (engine-historian judges, core-api acts).
		startRuleActions(database, mqttClient)
		handlersHook(database)

		// Subscribe to Alarm updates
		if err := mqttClient.Subscribe("sys/alarms/#", func(topic string, payload []byte) {
			handleAlarmEvent(topic, payload, database)
		}); err != nil {
			slog.Error("CRITICAL: failed to subscribe to alarms topic — alarm events will not be persisted", "error", err)
		} else {
			log.Println("Subscribed to alarm events")
		}

		// Sparkplug B commands (DCMD) of every organization: carried out on the
		// same path as the namespace's _set (the values themselves are the
		// historian's to read).
		if err := mqttClient.SubscribeRetained(sparkplugCommandFilter, func(topic string, payload []byte, retained bool) {
			handleSparkplugCommand(topic, payload, retained, database, mqttClient)
		}); err != nil {
			slog.Error("CRITICAL: failed to subscribe to Sparkplug commands — DCMD writes ignored", "error", err)
		} else {
			log.Println("Subscribed to Sparkplug B commands")
		}

		// Subscribe to write commands from external sources (cloud, mobile apps, etc.)
		if err := mqttClient.Subscribe("sys/write/#", func(topic string, payload []byte) {
			// Any login of the organization can publish here, the edge
			// installer's included: only organizations the platform
			// administrator enabled accept writes this way
			// (handlers.MQTTWriteOrgsSetting, System > MQTT).
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			org, ok := handlers.MQTTWriteAllowed(ctx, database, topic)
			cancel()
			if !ok {
				log.Printf("[WRITE CMD] REJECTED write on %q: organization %d does not accept writes over MQTT (System > MQTT)", topic, org)
				audit.LogSystem(database, fmt.Sprintf("mqtt:org-%d", org), audit.Entry{
					Action: "tag.write", Success: false,
					Details: map[string]interface{}{"topic": topic, "error": "writes over MQTT not enabled for this organization"},
				})
				return
			}
			handleWriteCommand(topic, payload, database, mqttClient, "mqtt")
		}); err != nil {
			log.Printf("Warning: Failed to subscribe to write command topic: %v", err)
		} else {
			log.Println("Subscribed to write commands from external sources")
		}

		// Subscribe to edge manager heartbeats: sys/edge/{org_id}/ping
		// Edge manager publishes every 30 s; we store the timestamp in Redis
		// with a 90 s TTL so the edge-status endpoint can detect offline edges.
		if err := mqttClient.Subscribe("sys/edge/#", func(topic string, payload []byte) {
			// topic format: sys/edge/{org_id}/ping
			parts := strings.Split(topic, "/")
			if len(parts) == 4 && parts[3] == "ping" {
				handlers.HandleEdgePing(context.Background(), parts[2], redisClient)
			}
		}); err != nil {
			log.Printf("Warning: Failed to subscribe to edge ping topic: %v", err)
		} else {
			log.Println("Subscribed to edge heartbeats")
		}
	}

	// Connect to cloud MQTT broker for receiving write commands from cloud
	// This is a SECOND connection specifically for cloud broker
	cloudConfig := getCloudMQTTConfig(database)
	var cloudMqttClient *mqtt.Client
	if cloudConfig != nil {
		log.Printf("[CLOUD MQTT] Connecting to cloud broker: %s:%d", cloudConfig.Host, cloudConfig.Port)

		cloudMqttCfg := mqtt.Config{
			Host:          cloudConfig.Host,
			Port:          cloudConfig.Port,
			Scheme:        mqtt.SchemeForPort(cloudConfig.Port),
			ClientID:      fmt.Sprintf("core-api-cloud-%d", time.Now().Unix()),
			CleanSession:  true,
			AutoReconnect: true,
			KeepAlive:     30 * time.Second,
			Username:      cloudConfig.Username,
			Password:      cloudConfig.Password,
		}

		cloudMqttClient = mqtt.NewClient(cloudMqttCfg)
		if err := cloudMqttClient.Connect(); err != nil {
			log.Printf("[CLOUD MQTT] Failed to connect to cloud broker: %v", err)
			log.Println("[CLOUD MQTT] Cloud write commands will not be available")
			cloudMqttClient = nil
		} else {
			log.Println("[CLOUD MQTT] Connected to cloud broker successfully")
			defer cloudMqttClient.Disconnect(250)

			// Subscribe to write commands from cloud broker
			cloudWriteTopic := fmt.Sprintf("%s/sys/write/#", cloudConfig.Prefix)
			if err := cloudMqttClient.Subscribe(cloudWriteTopic, func(topic string, payload []byte) {
				// {prefix}/sys/write/{org_id}/... -> sys/write/{org_id}/...
				cleanTopic := strings.TrimPrefix(topic, cloudConfig.Prefix+"/")
				log.Printf("[CLOUD MQTT] Received write command from cloud: %s -> %s", topic, cleanTopic)
				// The organization comes from a topic anybody on the cloud
				// broker can choose: only those the platform administrator
				// enabled accept writes from it (handlers.CloudWriteOrgsSetting).
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				org, ok := handlers.CloudWriteAllowed(ctx, database, cleanTopic)
				cancel()
				if !ok {
					log.Printf("[CLOUD MQTT] REJECTED write on %q: organization %d does not accept writes from the cloud broker (System > Cloud sync)", topic, org)
					return
				}
				handleWriteCommand(cleanTopic, payload, database, mqttClient, "cloud")
			}); err != nil {
				log.Printf("[CLOUD MQTT] Failed to subscribe to cloud write topic: %v", err)
			} else {
				log.Printf("[CLOUD MQTT] Subscribed to cloud write commands: %s", cloudWriteTopic)
			}
		}
	} else {
		log.Println("[CLOUD MQTT] Cloud sync disabled, cloud broker connection skipped")
	}

	log.Println("Industrial Edge Middleware - core-api starting...")

	// Create Gin router
	router := gin.Default()
	// X-Forwarded-For only from our own proxies: otherwise every client picks
	// its own IP, and the login rate limit with it.
	if err := middleware.ConfigureTrustedProxies(router, middleware.TrustedProxies()); err != nil {
		log.Fatalf("TRUSTED_PROXIES: %v", err)
	}

	// Request metrics — registered first so the observed latency includes every
	// other middleware, which is what a client actually waits for.
	router.Use(middleware.Metrics())

	// A change to the plant's configuration asks the Unified Namespace sync
	// for a pass: metadata republished, topics of what moved or went cleared.
	router.Use(unsResyncOnChange())

	// The Compliance pack (docs/modules/COMPLIANCE.md): an electronic signature
	// travels in the body of the request it signs ("signature"), picked up
	// here for whichever handler asks; every change made through the API and
	// every export leaves an audit record, unless its handler wrote one.
	router.Use(esign.Capture())
	router.Use(audit.Changes(database))

	// Security headers — applied to every response.
	// No HSTS here: core-api speaks plain HTTP behind the proxy, and HSTS is
	// set where TLS ends — Traefik (docker-compose.vps.yml, asserted by
	// test/e2e/deployment_vps_test.go), Coolify's Traefik labels and
	// caddy/Caddyfile.onprem.
	router.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-XSS-Protection", "1; mode=block")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Next()
	})

	// CORS — origins loaded from ALLOWED_ORIGINS env var (comma-separated).
	// Default covers localhost dev ports only; set explicitly for production.
	allowedOrigins := []string{"http://localhost:3000", "http://127.0.0.1:3000"}
	if raw := os.Getenv("ALLOWED_ORIGINS"); raw != "" {
		allowedOrigins = strings.Split(raw, ",")
		for i, o := range allowedOrigins {
			allowedOrigins[i] = strings.TrimSpace(o)
		}
	}
	router.Use(cors.New(cors.Config{
		AllowOrigins:     allowedOrigins,
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization", "X-Organization-ID"},
		ExposeHeaders:    []string{"Content-Length", pagecursor.Header},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))

	// Wire up Mosquitto Dynamic Security client (requires MQTT_USERNAME to be the admin user)
	var dynsecClient *mqtt.DynsecClient
	if mqttUser != "" {
		dynsecClient = mqtt.NewDynsecClient(mqttClient)
		slog.Info("Mosquitto Dynamic Security client ready")
		// Every organization's broker roles follow its sites and gateways, and
		// are rebuilt once at start-up — so roles made by an older, wider ACL
		// builder are corrected on the first restart. See MQTTRoleReconciler.
		go handlers.NewMQTTRoleReconciler(database, dynsecClient).Run(context.Background(), time.Minute)
	}

	// Health check handler (declared early — used both in unauthenticated /health routes and inside api group)
	healthH := handlers.NewHealthHandler(database, redisClient)

	// Create handlers with MQTT client and Redis client
	orgsHandler := handlers.NewOrganizationsHandler(database, mqttClient, dynsecClient)
	sitesHandler := handlers.NewSitesHandler(database, mqttClient, dynsecClient)
	areasHandler := handlers.NewAreasHandler(database, mqttClient)
	gatewaysHandler := handlers.NewGatewaysHandler(database, mqttClient, redisClient)
	gatewaysHandler.SetDynsec(dynsecClient)
	tagsHandler := handlers.NewTagsHandler(database, mqttClient, redisClient)
	alarmsHandler := handlers.NewAlarmHandler(database, mqttClient)
	realtimeHandler := handlers.NewRealtimeHandler(redisClient, allowedOrigins)

	// Create settings manager for publish mode configuration
	settingsMgr := settings.NewManager(database)

	// Create history handler with PostgreSQL (no InfluxDB)
	historyHandler := handlers.NewHistoryHandler(database)

	systemHandler := handlers.NewSystemHandler(database, mqttClient, settingsMgr)
	mqttClientsHandler := handlers.NewMQTTExternalClientsHandler(database, dynsecClient)
	// Typed-nil guard: a nil *redis.Client inside the interface would pass
	// the nil check and panic on first Get — attach only when connected.
	if redisClient != nil {
		systemHandler.SetRedisClient(redisClient)
	}
	notificationsHandler := handlers.NewNotificationsHandler(notifDispatcher)
	diagnosticsHandler := handlers.NewDiagnosticsHandler(database, redisClient)

	// Create auth service and handler
	// Every authenticated request checks that its token has not been retired
	// (password change, new role, deleted user): see middleware.RequireAuth.
	middleware.TokenVersionLookup = func(ctx context.Context, userID int) (int, error) {
		var v int
		err := database.QueryRowContext(ctx, `SELECT COALESCE(token_version, 0) FROM users WHERE id = $1`, userID).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, middleware.ErrUserGone
		}
		return v, err
	}
	authService := auth.NewService(database)
	// Report download links are signed with a key derived from the JWT
	// secret (internal/reports/link.go).
	reportLinkKey := reports.LinkKey(auth.SecretKey)
	authHandler := handlers.NewAuthHandler(authService, database)

	// Alarm notification fan-out (email, Telegram, ...). Loads its own
	// settings from global_settings and re-reads them once a minute, so
	// the admin UI's edits take effect without a restart.
	notifDispatcher = notifications.NewDispatcher(database)
	// Wire la verifica maintenance window: il dispatcher silenzia le
	// notifiche durante una finestra attiva ma continua a registrare
	// l'allarme in DB. Closure cattura il db handle (handlers.IsInMaintenance
	// resta puro — niente package state).
	notifDispatcher.MaintenanceCheck = func(orgID int) bool {
		return handlers.IsInMaintenance(database, orgID)
	}
	// Web Push to the users' phones (docs/modules/MOBILE.md): the VAPID key pair is
	// generated at the first start and kept encrypted with ENCRYPTION_KEY;
	// without one, push is off and says why. The "push" channel joins the
	// others in the dispatcher.
	pushCtx, pushCancel := context.WithTimeout(context.Background(), 15*time.Second)
	pushService := push.NewService(pushCtx, database)
	pushCancel()
	notifDispatcher.SetPush(pushService)

	// Create users handler
	usersHandler := handlers.NewUsersHandler(database)

	// Create audit handler
	auditHandler := handlers.NewAuditHandler(database)

	// OAuth 2.1 authorization server. It sits outside /api because these paths
	// are fixed by the specs — a client discovers them, it does not read our
	// documentation — and because the browser reaches them directly.
	//
	// OPENEDGE_PUBLIC_URL is what goes into the metadata and the redirects.
	// Leaving it unset derives it from the request, which works behind a
	// well-configured proxy and produces confusing URLs behind a bad one.
	oauthHandler := handlers.NewOAuthHandler(database, authService, os.Getenv("OPENEDGE_PUBLIC_URL"))
	router.GET("/.well-known/oauth-authorization-server", oauthHandler.Metadata)
	// Some clients probe the OpenID Connect path instead; the document is the
	// same one, and answering is cheaper than the support ticket.
	router.GET("/.well-known/openid-configuration", oauthHandler.Metadata)

	oauth := router.Group("/oauth")
	oauth.Use(middleware.GlobalRateLimit())
	{
		// Registration is open by specification. The login limiter caps how
		// fast a stranger can fill the table.
		oauth.POST("/register", middleware.LoginRateLimit(), oauthHandler.Register)
		oauth.GET("/authorize", oauthHandler.Authorize)
		// This one takes a password, so it is a login and is limited like one.
		oauth.POST("/authorize", middleware.LoginRateLimit(), oauthHandler.Decision)
		// These two do not. What they check are 256-bit values we generated,
		// which nobody guesses, and every connected client comes back here
		// each hour to refresh. Limiting them at login speed would offer no
		// protection and would break a site whose clients share one NAT
		// address — so they get the ordinary API limit instead.
		oauth.POST("/token", oauthHandler.Token)
		oauth.POST("/revoke", oauthHandler.Revoke)
	}

	// Register routes
	api := router.Group("/api")
	api.Use(middleware.GlobalRateLimit())
	{
		// Auth endpoints (public)
		auth := api.Group("/auth")
		{
			auth.POST("/login", middleware.LoginRateLimit(), authHandler.Login)
		}
		// Which applications the signed-in user has granted access to, and how
		// to take it back. A consent screen that can be answered but never
		// revisited is a decision made once and then unreviewable.
		oauthMe := api.Group("/oauth", middleware.RequireAuth)
		{
			oauthMe.GET("/authorizations", oauthHandler.ListAuthorizations)
			oauthMe.DELETE("/authorizations/:client_id", oauthHandler.RevokeAuthorization)
		}

		// Authenticated user self-service
		authMe := api.Group("/auth")
		authMe.Use(middleware.RequireAuth)
		{
			authMe.GET("/me", authHandler.Me)
			authMe.PUT("/me/password", authHandler.ChangePassword)
			authMe.POST("/logout", authHandler.Logout)
			authMe.GET("/mfa/status", authHandler.MFAStatus)
			authMe.POST("/mfa/setup", authHandler.MFASetup)
			authMe.POST("/mfa/enable", authHandler.MFAEnable)
			authMe.DELETE("/mfa/disable", authHandler.MFADisable)
			authMe.POST("/mfa/recovery-codes", authHandler.MFARegenerateCodes)
		}
		// The browser's own MQTT identity.
		//
		// The web UI watches live values over a WebSocket straight to the broker
		// and used to do it with no credentials at all — which, behind the cloud
		// proxy, meant anyone on the internet could subscribe to every tenant's
		// data and publish setpoint writes. The listener is authenticated again;
		// this is where a signed-in session gets a read-only identity for its own
		// organization.
		mqttUICreds := handlers.NewMQTTUICredentialsHandler(database, dynsecClient)
		api.GET("/mqtt/ui-credentials",
			middleware.RequireAuth, middleware.OrganizationContext(), mqttUICreds.Get)

		// The module catalog: core and vertical packs, from which the web UI
		// builds its menu filter and the Modules page.
		api.GET("/modules/catalog", middleware.RequireAuth, handlers.GetModuleCatalog)

		// Organizations endpoints
		orgs := api.Group("/organizations")
		orgs.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			// Creating a tenant is a platform action. An org-scoped admin passes
			// RequireRole(admin), and nothing else stopped them from opening new
			// organizations on the platform.
			orgs.POST("", middleware.RequireGlobalAdmin(), orgsHandler.Create)
			orgs.GET("", orgsHandler.List)
			orgs.GET("/:id", orgsHandler.Get)
			orgs.PUT("/:id", middleware.RequireRole(models.RoleAdmin), orgsHandler.Update)
			orgs.PUT("/:id/mfa-required", middleware.RequireRole(models.RoleAdmin), orgsHandler.SetMFARequired)
			// The logo: everyone in the organization sees it, its admins change it.
			orgs.GET("/:id/logo", orgsHandler.GetLogo)
			orgs.PUT("/:id/logo", middleware.RequireRole(models.RoleAdmin), orgsHandler.SetLogo)
			orgs.DELETE("/:id/logo", middleware.RequireRole(models.RoleAdmin), orgsHandler.DeleteLogo)
			// Modules (internal/modules): everyone in the org reads, only a
			// global admin changes — the packs are the platform's offer.
			orgs.GET("/:id/modules", orgsHandler.GetModules)
			orgs.PUT("/:id/modules", middleware.RequireGlobalAdmin(), orgsHandler.SetModules)
			orgs.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), orgsHandler.Delete)
		}

		// Multi-tenant protected endpoints - require organization context
		// Sites endpoints
		sites := api.Group("/sites")
		sites.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			sites.POST("", middleware.RequireRole(models.RoleAdmin), sitesHandler.Create)
			sites.GET("", sitesHandler.List)
			sites.GET("/:id", sitesHandler.Get)
			sites.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), sitesHandler.Delete)
			sites.PUT("/:id", middleware.RequireRole(models.RoleAdmin), sitesHandler.Update)
		}

		// Areas endpoints
		areas := api.Group("/areas")
		areas.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			areas.POST("", middleware.RequireRole(models.RoleAdmin), areasHandler.Create)
			areas.GET("", areasHandler.List)
			areas.GET("/:id", areasHandler.Get)
			areas.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), areasHandler.Delete)
			areas.PUT("/:id", middleware.RequireRole(models.RoleAdmin), areasHandler.Update)
		}

		// Gateways endpoints
		// Payload decoders for MQTT gateways: shipped presets, and a dry run
		// on a pasted message. Admin only — the test runs a script.
		decodersHandler := handlers.NewDecodersHandler()
		decoders := api.Group("/decoders", middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin))
		{
			decoders.GET("/presets", decodersHandler.Presets)
			decoders.POST("/test", decodersHandler.Test)
		}

		gateways := api.Group("/gateways")
		gateways.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			gateways.POST("", middleware.RequireRole(models.RoleAdmin), gatewaysHandler.Create)
			gateways.GET("", gatewaysHandler.List)
			gateways.GET("/:id", gatewaysHandler.Get)
			gateways.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), gatewaysHandler.Delete)
			gateways.PUT("/:id", middleware.RequireRole(models.RoleAdmin), gatewaysHandler.Update)
			gateways.POST("/:id/test", middleware.RequireRole(models.RoleAdmin), gatewaysHandler.TestConnection)
			gateways.POST("/:id/browse", middleware.RequireRole(models.RoleAdmin), gatewaysHandler.BrowseNodes)
			gateways.GET("/:id/opcua-certificate", middleware.RequireRole(models.RoleAdmin), gatewaysHandler.OPCUACertificate)
			gateways.DELETE("/:id/opcua-server-trust", middleware.RequireRole(models.RoleAdmin), gatewaysHandler.ResetOPCUAServerTrust)
			gateways.GET("/:id/alarms/count", alarmsHandler.GetGatewayAlarmCounts)
			// LoRaWAN device management
			lorawanHandler := handlers.NewLoRaWANHandler(database, mqttClient)
			gateways.GET("/:id/lorawan/devices", lorawanHandler.ListDevices)
			gateways.POST("/:id/lorawan/devices/import", middleware.RequireRole(models.RoleAdmin), lorawanHandler.ImportTags)
			gateways.POST("/:id/lorawan/downlink", middleware.RequireRole(models.RoleAdmin), lorawanHandler.Downlink)

			// BACnet network catalog: scan, browse, import tags.
			bacnetHandler := handlers.NewBACnetHandler(database, mqttClient)
			gateways.POST("/:id/bacnet/discover", middleware.RequireRole(models.RoleAdmin), bacnetHandler.Discover)
			gateways.GET("/:id/bacnet/devices", bacnetHandler.Devices)
			gateways.GET("/:id/bacnet/devices/:device/objects", bacnetHandler.Objects)
			gateways.POST("/:id/bacnet/import", middleware.RequireRole(models.RoleAdmin), bacnetHandler.Import)
			gateways.GET("/:id/bacnet/alarms", bacnetHandler.Alarms)
			// M-Bus: scan the bus, the meters and their records, import tags.
			mbusHandler := handlers.NewMBusHandler(database, mqttClient)
			gateways.POST("/:id/mbus/discover", middleware.RequireRole(models.RoleAdmin), mbusHandler.Discover)
			gateways.GET("/:id/mbus/meters", mbusHandler.Meters)
			gateways.POST("/:id/mbus/import", middleware.RequireRole(models.RoleAdmin), mbusHandler.Import)
			// SNMP: walk the agent, the objects found, import tags, the traps.
			snmpHandler := handlers.NewSNMPHandler(database, mqttClient)
			gateways.POST("/:id/snmp/discover", middleware.RequireRole(models.RoleAdmin), snmpHandler.Discover)
			gateways.GET("/:id/snmp/objects", snmpHandler.Objects)
			gateways.POST("/:id/snmp/import", middleware.RequireRole(models.RoleAdmin), snmpHandler.Import)
			gateways.GET("/:id/snmp/traps", snmpHandler.Traps)
			// EtherNet/IP: the controller's tag list, import tags.
			enipHandler := handlers.NewENIPHandler(database, mqttClient)
			gateways.POST("/:id/enip/discover", middleware.RequireRole(models.RoleAdmin), enipHandler.Discover)
			gateways.GET("/:id/enip/tags", enipHandler.Tags)
			gateways.POST("/:id/enip/import", middleware.RequireRole(models.RoleAdmin), enipHandler.Import)
			// Wireless M-Bus: the meters heard, their keys, import tags.
			wmbusHandler := handlers.NewWMBusHandler(database, mqttClient)
			gateways.GET("/:id/wmbus/meters", wmbusHandler.Meters)
			gateways.PUT("/:id/wmbus/meters/:meter/key", middleware.RequireRole(models.RoleAdmin), wmbusHandler.SetKey)
			gateways.DELETE("/:id/wmbus/meters/:meter/key", middleware.RequireRole(models.RoleAdmin), wmbusHandler.DeleteKey)
			gateways.POST("/:id/wmbus/import", middleware.RequireRole(models.RoleAdmin), wmbusHandler.Import)
			// IEC 104 and DNP3: interrogate the station, the points it
			// reported, import tags.
			telecontrolHandler := handlers.NewTelecontrolHandler(database, mqttClient)
			gateways.POST("/:id/telecontrol/discover", middleware.RequireRole(models.RoleAdmin), telecontrolHandler.Discover)
			gateways.GET("/:id/telecontrol/points", telecontrolHandler.Points)
			gateways.POST("/:id/telecontrol/import", middleware.RequireRole(models.RoleAdmin), telecontrolHandler.Import)
			// SunSpec on a Modbus gateway (the Utility pack's renewables
			// module): walk the model chain, the models decoded, import.
			sunspecHandler := handlers.NewSunSpecHandler(database, mqttClient)
			renewablesOn := middleware.RequireModule(database, modules.Renewables)
			gateways.POST("/:id/sunspec/discover", renewablesOn, middleware.RequireRole(models.RoleAdmin), sunspecHandler.Discover)
			gateways.GET("/:id/sunspec", renewablesOn, sunspecHandler.Models)
			gateways.POST("/:id/sunspec/import", renewablesOn, middleware.RequireRole(models.RoleAdmin), sunspecHandler.Import)
			// KNX: group addresses from the ETS project, and the bus monitor.
			knxHandler := handlers.NewKNXHandler(database, mqttClient)
			gateways.POST("/:id/knx/import", middleware.RequireRole(models.RoleAdmin), knxHandler.Import)
			gateways.GET("/:id/knx/seen", knxHandler.Seen)
			gateways.GET("/:id/bacnet/trendlogs", bacnetHandler.TrendLogs)
			// Schedules and calendars: the Edifici/BMS pack's "schedules"
			// module, inside the gateway's (core) BACnet routes.
			schedulesOn := middleware.RequireModule(database, modules.Schedules)
			gateways.GET("/:id/bacnet/devices/:device/schedules", schedulesOn, bacnetHandler.Schedules)
			gateways.POST("/:id/bacnet/devices/:device/schedules/refresh", schedulesOn, bacnetHandler.RefreshSchedules)
			// Changing a schedule is a command: the write permission.
			gateways.PUT("/:id/bacnet/devices/:device/schedules/:kind/:instance", schedulesOn,
				middleware.RequirePermission(database, middleware.PermWriteTags), bacnetHandler.WriteSchedule)
		}

		// Inventory — the list of what is actually installed, which is the
		// document a customer asks for at handover and an auditor asks for
		// under NIS2. Read-only, and scoped from the token rather than from
		// anything the caller can set.
		inventoryHandler := handlers.NewInventoryHandler(database)
		inventoryGroup := api.Group("/inventory")
		inventoryGroup.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			inventoryGroup.GET("", inventoryHandler.GetInventory)
			inventoryGroup.GET("/export.csv", inventoryHandler.ExportInventoryCSV)
		}

		// Tag forecasting (internal/forecast, docs/modules/FORECASTING.md). On unless
		// FORECAST_ENABLED=false. The statistical engine is always there;
		// FORECASTER_URL adds the model served by services/forecaster, and the
		// runner keeps, per tag, whichever did better on the known history.
		var forecastRunner *forecast.Runner
		if getEnv("FORECAST_ENABLED", "true") != "false" {
			forecastRunner = forecast.NewRunner(database, getEnv("FORECASTER_URL", ""))
			// A predicted alarm goes where alarms go, once, when it becomes
			// likely or almost certain.
			forecastRunner.OnRisk = func(n forecast.RiskNotice) { announceForecastRisk(notifDispatcher, n) }
			forecastRunner.OnOutlook = func(n forecast.OutlookNotice) { announceOutlook(database, notifDispatcher, &n) }
			// It is told once: not in a maintenance window, where it would be lost.
			forecastRunner.Outlooks.Quiet = notifDispatcher.MaintenanceCheck
			go forecastRunner.Start(context.Background())
		}
		forecastHandler := handlers.NewForecastHandler(database, forecastRunner)
		forecastGroup := api.Group("/forecast")
		forecastGroup.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Forecast))
		{
			forecastGroup.GET("/overview", forecastHandler.Overview)
			// Weeks ahead: what is coming, and the questions people ask. Anyone
			// can ask and save; the handler lets its author or an admin change one.
			forecastGroup.GET("/upcoming", forecastHandler.Upcoming)
			forecastGroup.GET("/questions", forecastHandler.ListQuestions)
			forecastGroup.GET("/questions/suggestions", forecastHandler.SuggestQuestions)
			forecastGroup.POST("/questions", forecastHandler.CreateQuestion)
			forecastGroup.GET("/questions/preview", forecastHandler.PreviewQuestion)
			forecastGroup.PUT("/questions/:id", forecastHandler.UpdateQuestion)
			forecastGroup.DELETE("/questions/:id", forecastHandler.DeleteQuestion)
			// Machines: tags grouped per machine, with a health from their forecasts.
			forecastGroup.GET("/assets", forecastHandler.ListAssets)
			forecastGroup.GET("/assets/:id", forecastHandler.GetAsset)
			forecastGroup.GET("/oee", forecastHandler.OEEForecasts)
			forecastGroup.POST("/assets", middleware.RequireRole(models.RoleAdmin), forecastHandler.CreateAsset)
			forecastGroup.POST("/assets/from-gateways", middleware.RequireRole(models.RoleAdmin), forecastHandler.AssetsFromGateways)
			forecastGroup.PUT("/assets/:id", middleware.RequireRole(models.RoleAdmin), forecastHandler.UpdateAsset)
			forecastGroup.DELETE("/assets/:id", middleware.RequireRole(models.RoleAdmin), forecastHandler.DeleteAsset)
			forecastGroup.GET("/profiles", forecastHandler.GetProfile)
			forecastGroup.GET("/profiles/custom", forecastHandler.CustomProfiles)
			forecastGroup.PUT("/profiles", middleware.RequireRole(models.RoleAdmin), forecastHandler.PutProfile)
		}

		// Tags endpoints
		tags := api.Group("/tags")
		tags.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			log.Println("[API] Registering Tags routes including Import/Export")
			// Import/Export endpoints for bulk tag management - params must be registered before wildcards if possible (though Gin handles priority)
			tags.POST("/import", middleware.RequireRole(models.RoleAdmin), tagsHandler.ImportTags)
			// A CSV or Excel sheet: previewed row by row, then applied.
			tags.POST("/import/file", middleware.RequireRole(models.RoleAdmin), tagsHandler.ImportTagSheet)
			tags.GET("/import/template",
				middleware.RequirePermission(database, middleware.PermExportConfig),
				tagsHandler.TagImportTemplate)
			// Bulk export is how a tenant's data leaves the platform, and it was
			// open to every authenticated account.
			tags.GET("/export",
				middleware.RequirePermission(database, middleware.PermExportConfig),
				tagsHandler.ExportTags)
			tags.PUT("/reorder", middleware.RequireRole(models.RoleAdmin), tagsHandler.ReorderTags)

			// Tag hierarchy endpoints for trend page
			tags.GET("/hierarchy", tagsHandler.GetHierarchy)
			tags.GET("/with-hierarchy", tagsHandler.ListWithHierarchy)

			// Alarm configuration per tag
			tags.GET("/:id/alarms", alarmsHandler.GetTagAlarmConfig)
			tags.PUT("/:id/alarms", middleware.RequireRole(models.RoleAdmin), alarmsHandler.SaveTagAlarmConfig)

			// The tag's latest forecast, and one made now.
			// The forecast module's, inside the (core) tag routes.
			forecastOn := middleware.RequireModule(database, modules.Forecast)
			tags.GET("/:id/forecast", forecastOn, forecastHandler.GetTagForecast)
			tags.POST("/:id/forecast/refresh", forecastOn, middleware.RequireRole(models.RoleAdmin), forecastHandler.RefreshTagForecast)

			tags.POST("", middleware.RequireRole(models.RoleAdmin), tagsHandler.Create)
			tags.GET("", tagsHandler.List)
			tags.GET("/:id", tagsHandler.Get)
			tags.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), tagsHandler.Delete)
			tags.PUT("/:id", middleware.RequireRole(models.RoleAdmin), tagsHandler.Update)
			tags.GET("/:id/current", tagsHandler.GetCurrentValue)
			tags.GET("/:id/shadow", tagsHandler.GetShadow)
			tags.GET("/shadows", tagsHandler.GetShadowBatch)
			// Commanding a physical output is the most consequential thing this
			// API does, and it was the one mutating tag route with no check at
			// all: Create, Update and Delete each require admin, while /write
			// accepted any authenticated user in the organization.
			//
			// The granular permission existed the whole time — can_write_tags,
			// stored per user, editable from the Users page, with this very
			// middleware written to enforce it — and RequirePermission was
			// mounted on no route in the codebase. Unchecking the box saved,
			// displayed as unchecked, and changed nothing.
			//
			// Admins pass unconditionally (see RequirePermission); everyone else
			// needs the flag. Users with no row default to denied, so after this
			// upgrade an operator who was writing setpoints yesterday must be
			// granted the permission explicitly — deliberately, because the
			// alternative is inferring consent to command a plant.
			tags.POST("/:id/write",
				middleware.RequirePermission(database, middleware.PermWriteTags),
				tagsHandler.Write)
			// Giving back a BACnet command: a write, as far as permission goes.
			tags.POST("/:id/release",
				middleware.RequirePermission(database, middleware.PermWriteTags),
				tagsHandler.Release)
		}

		// Calculated tags and rules (internal/calc, docs/modules/CALCULATED_TAGS.md):
		// core. Any member of the organization reads them and tries an
		// expression; administrators change them (a rule's actions write to
		// the plant).
		var currentValues handlers.CurrentValues
		if redisClient != nil {
			currentValues = handlers.RedisCurrentValues(redisClient.Get)
		}
		calcHandler := handlers.NewCalcHandler(database, mqttClient, currentValues)
		calcTags := api.Group("/calculated-tags")
		calcTags.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			calcTags.GET("", calcHandler.ListCalculated)
			calcTags.GET("/dependencies", calcHandler.Dependencies)
			calcTags.POST("/test", calcHandler.TestCalculated)
			calcTags.GET("/:id", calcHandler.GetCalculated)
			calcTags.POST("", middleware.RequireRole(models.RoleAdmin), calcHandler.CreateCalculated)
			calcTags.PUT("/:id", middleware.RequireRole(models.RoleAdmin), calcHandler.UpdateCalculated)
			calcTags.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), calcHandler.DeleteCalculated)
		}
		rules := api.Group("/rules")
		rules.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			rules.GET("", calcHandler.ListRules)
			rules.POST("/test", calcHandler.TestRule)
			rules.GET("/:id", calcHandler.GetRule)
			rules.GET("/:id/events", calcHandler.RuleEvents)
			rules.POST("", middleware.RequireRole(models.RoleAdmin), calcHandler.CreateRule)
			rules.PUT("/:id", middleware.RequireRole(models.RoleAdmin), calcHandler.UpdateRule)
			rules.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), calcHandler.DeleteRule)
		}

		// One Node for the process: in shared mode it holds the advisory lock
		// that makes this server the active one, and a second Node would
		// compete with the first for it.
		haNode := cluster.FromEnv(database)
		nightFlowNode = haNode
		haHandler = handlers.NewHAHandler(haNode)
		// The alarm workflow: console, acknowledgements, shelving,
		// escalations, on-call (docs/modules/ALARMS.md). Its worker runs on the
		// active server.
		startAlarmWorkflow(database, redisClient, haNode)
		alarmFlowHandler := handlers.NewAlarmWorkflowHandler(database, alarmFlow, mqttClient)

		// Alarms endpoints (Global logic for viewing and acknowledging)
		alarms := api.Group("/alarms")
		alarms.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			alarms.GET("/active", alarmsHandler.GetActiveAlarms)
			alarms.GET("/history", alarmsHandler.GetAlarmHistory)
			alarms.GET("/count/all", alarmsHandler.GetAllAlarmCounts)
			alarms.GET("/:id", alarmsHandler.GetAlarm)
			// Acknowledging an alarm is an operator's core job, and requiring
			// admin for it is how a control room ends up sharing one admin login.
			// RequirePermission still admits every admin, so this only widens who
			// CAN be given the task — which is what the checkbox promised.
			alarms.POST("/:id/ack",
				middleware.RequirePermission(database, middleware.PermAckAlarms),
				alarmsHandler.AcknowledgeAlarm)
			alarms.DELETE("/history/all", middleware.RequireRole(models.RoleAdmin), alarmsHandler.DeleteAllAlarmHistory)
			alarms.DELETE("/history/:id", middleware.RequireRole(models.RoleAdmin), alarmsHandler.DeleteAlarmHistory)

			// The alarm workflow (ISA-18.2): the console, bulk
			// acknowledgement with a comment, notes, shelving (operators with
			// the ack permission), out of service and closing (administrators),
			// the KPIs, the master alarm database, escalation and on-call.
			alarms.GET("/console", alarmFlowHandler.Console)
			alarms.GET("/kpi", alarmFlowHandler.KPI)
			alarms.GET("/shelved", alarmFlowHandler.Shelved)
			alarms.GET("/definitions", alarmFlowHandler.Definitions)
			alarms.GET("/settings", alarmFlowHandler.GetSettings)
			alarms.PUT("/settings", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.PutSettings)
			alarms.POST("/ack", middleware.RequirePermission(database, middleware.PermAckAlarms), alarmFlowHandler.AckMany)
			alarms.POST("/:id/notes", middleware.RequirePermission(database, middleware.PermAckAlarms), alarmFlowHandler.Note)
			alarms.POST("/:id/close", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.Close)
			alarms.POST("/shelve", middleware.RequirePermission(database, middleware.PermAckAlarms), alarmFlowHandler.Shelve)
			alarms.POST("/unshelve", middleware.RequirePermission(database, middleware.PermAckAlarms), alarmFlowHandler.Unshelve)
			alarms.POST("/out-of-service", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.OutOfService)
			alarms.POST("/return-to-service", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.ReturnToService)
			alarms.GET("/escalation-policies", alarmFlowHandler.ListPolicies)
			alarms.GET("/escalation-policies/:id", alarmFlowHandler.GetPolicy)
			alarms.POST("/escalation-policies", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.SavePolicy)
			alarms.PUT("/escalation-policies/:id", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.SavePolicy)
			alarms.DELETE("/escalation-policies/:id", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.DeletePolicy)
			alarms.GET("/oncall/now", alarmFlowHandler.OnCallNow)
			alarms.GET("/oncall/schedules", alarmFlowHandler.ListSchedules)
			alarms.GET("/oncall/schedules/:id", alarmFlowHandler.GetSchedule)
			alarms.POST("/oncall/schedules", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.SaveSchedule)
			alarms.PUT("/oncall/schedules/:id", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.SaveSchedule)
			alarms.DELETE("/oncall/schedules/:id", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.DeleteSchedule)
			alarms.POST("/oncall/schedules/:id/overrides", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.AddOverride)
			alarms.DELETE("/oncall/schedules/:id/overrides/:oid", middleware.RequireRole(models.RoleAdmin), alarmFlowHandler.DeleteOverride)
		}

		// System endpoints
		system := api.Group("/system")
		system.Use(middleware.RequireAuth)
		{
			system.POST("/reload", middleware.RequireGlobalAdmin(), systemHandler.Reload)
			// Active/standby: the pair's state and replication.
			system.GET("/ha", middleware.RequireGlobalAdmin(), haHandler.Status)
			// GET /system/settings used to be open to any authenticated user AND
			// returned decrypted broker/cloud passwords — a credential leak.
			//
			// Then it was gated to RequireRole(admin), which an ORGANIZATION's
			// admin also passes. These settings are the platform's, not an
			// organization's: one tenant's admin could point the cloud sync at
			// a broker of their own and receive every tenant's data, or switch
			// the broker off for all of them. Global admin only, like backup.
			system.GET("/settings", middleware.RequireGlobalAdmin(), systemHandler.GetSettings)
			system.PUT("/settings", middleware.RequireGlobalAdmin(), systemHandler.UpdateSettings)
			// Tries a broker the settings page is about to save.
			system.POST("/mqtt/test", middleware.RequireGlobalAdmin(), systemHandler.TestMQTTBroker)
			system.POST("/mqtt/republish-retained", middleware.RequireGlobalAdmin(), systemHandler.RepublishRetained)

			// Global-admin maintenance over every org's external MQTT logins,
			// plus the read-only broker reconciliation view.
			system.GET("/mqtt/external-clients", middleware.RequireGlobalAdmin(), mqttClientsHandler.ListAll)
			system.GET("/mqtt/external-clients/:id/password", middleware.RequireGlobalAdmin(), mqttClientsHandler.RevealGlobal)
			system.GET("/mqtt/broker-clients", middleware.RequireGlobalAdmin(), mqttClientsHandler.BrokerList)
			system.GET("/metrics", systemHandler.GetMetrics)
			// The release this server runs (docs/development/RELEASES.md); any logged-in user.
			system.GET("/version", handlers.SystemVersion)
			// Fire a synthetic alarm to every configured notification channel.
			// Operator-facing "is my SMTP / Telegram setup actually working?"
			// button — returns per-channel success/error.
			system.POST("/notifications/test", middleware.RequireGlobalAdmin(), notificationsHandler.SendTest)
			// Hardware + service health snapshot. Used by the System /
			// Diagnostics page so an operator can see disk fill, CPU load,
			// link errors and the postgres/redis ping in one place.
			system.GET("/diagnostics", diagnosticsHandler.Get)

			// Backup & Restore
			backupHandler := handlers.NewBackupHandler(database, mqttClient)
			// A failed backup has to reach the operator, not just the log.
			backupHandler.SetNotifier(notifDispatcher)
			system.GET("/backup", middleware.RequireGlobalAdmin(), backupHandler.ExportBackup)
			system.POST("/restore", middleware.RequireGlobalAdmin(), backupHandler.ImportRestore)
			system.POST("/restore/restart", middleware.RequireGlobalAdmin(), backupHandler.PostRestore)

			// Automatic backup settings
			backupHandler.EnsureTimescaleDBStructures()
			// Answered at startup rather than at three in the morning by a
			// backup that is not there.
			backupHandler.CheckBackupPathWritable()
			system.GET("/backup/settings", middleware.RequireGlobalAdmin(), backupHandler.GetBackupSettings)
			system.PUT("/backup/settings", middleware.RequireGlobalAdmin(), backupHandler.UpdateBackupSettings)
			system.GET("/backup/list", middleware.RequireGlobalAdmin(), backupHandler.ListBackups)
			system.GET("/backup/files/:filename", middleware.RequireGlobalAdmin(), backupHandler.DownloadBackup)
			system.DELETE("/backup/files/:filename", middleware.RequireGlobalAdmin(), backupHandler.DeleteBackup)
			system.GET("/backup/catalog", middleware.RequireGlobalAdmin(), backupHandler.GetCatalog)
			system.GET("/backup/audit", middleware.RequireGlobalAdmin(), backupHandler.GetAudit)
			// Runs the scheduled backup on demand: the only way to find out
			// whether the unattended one works without waiting for the night.
			system.POST("/backup/run", middleware.RequireGlobalAdmin(), backupHandler.RunBackupNow)

			// Start backup scheduler
			go startBackupScheduler(backupHandler)

			// Watch the gateways. The drivers have always published their link
			// state on sys/health/{id}; until now the only thing that read it
			// was a colored dot in the web UI, so an outage at three in the
			// morning was found by the first shift.
			//
			// Six minutes of silence: the drivers that publish periodically do
			// so every ten to thirty seconds, so this is more than a dozen
			// missed messages — far too many to be a slow broker, and short
			// enough that nobody loses a night of production over it.
			gwWatcher := gatewayhealth.NewWatcher(database, gatewayAnnouncer{d: notifDispatcher},
				gatewayhealth.Config{Silence: 6 * time.Minute})
			go gwWatcher.Run(context.Background(), 1*time.Minute)

			// And the database under all of it. Five minutes: none of the three
			// things it looks for — a background job that stopped, a saturated
			// pool, a statement stuck for hours — turns around in less, and the
			// check itself takes a connection from the pool it is reporting on.
			dbWatcher := dbhealth.NewWatcher(database, dbAnnouncer{d: notifDispatcher},
				dbhealth.DefaultThresholds())
			go dbWatcher.Run(context.Background(), 5*time.Minute)
		}

		config := api.Group("/config")
		config.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin))
		{
			config.GET("/export", systemHandler.ExportConfig)
			config.POST("/import", systemHandler.ImportConfig)
		}

		// Users management endpoints (admin only)
		users := api.Group("/users")
		users.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin))
		{
			users.GET("", usersHandler.List)
			users.POST("", usersHandler.Create)
			users.PUT("/:id", usersHandler.Update)
			users.DELETE("/:id", usersHandler.Delete)
			users.POST("/:id/unlock", usersHandler.Unlock)
		}

		// CSV reports — operator-facing exports for history, alarms and the
		// org-wide audit log. Standard ranges + optional tag filter.
		reportsHandler := handlers.NewReportsHandler(database)
		reportService := &reports.Service{
			DB:        database,
			Store:     &reports.Store{DB: database},
			Node:      haNode,
			NodeName:  haNode.Name,
			LinkKey:   reportLinkKey,
			PublicURL: os.Getenv("OPENEDGE_PUBLIC_URL"),
			Mail: func(ctx context.Context, to []string, subject, body string, atts []notifications.Attachment) error {
				return notifications.SendMail(ctx, database, to, subject, body, atts)
			},
			MailConfigured: func() bool { return notifications.SMTPConfigured(database) },
		}
		go reportService.Start(context.Background())
		scheduledReports := handlers.NewScheduledReportsHandler(reportService)
		reports := api.Group("/reports")
		reports.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			reports.GET("/history.csv", reportsHandler.HistoryCSV)
			reports.GET("/alarms.csv", reportsHandler.AlarmsCSV)
			// Audit log spans every user across the platform, so it is
			// gated behind global admin only — org admins read their own
			// scoped events through other UI surfaces.
			reports.GET("/audit.csv", middleware.RequireGlobalAdmin(), reportsHandler.AuditCSV)

			// The end-of-month document: what is installed, what stopped, for
			// how long, and what was done about it. Scoped from the token like
			// everything else here.
			serviceReport := handlers.NewServiceReportHandler(database)
			reports.GET("/service-report", serviceReport.GetServiceReport)
			reports.GET("/service-report.html", serviceReport.DownloadServiceReport)

			// Scheduled reports (internal/reports, docs/modules/REPORTS.md): templates
			// rendered to PDF and Excel over a period, optionally by time band,
			// queued, archived and emailed. Everyone in the organization reads
			// and downloads; editing and running take can_manage_reports
			// (admins have it).
			manage := middleware.RequirePermission(database, middleware.PermManageReports)
			reports.GET("/meta", scheduledReports.Meta)
			reports.GET("/settings", scheduledReports.GetSettings)
			reports.GET("/recipients", manage, scheduledReports.Recipients)
			reports.PUT("/settings", manage, scheduledReports.PutSettings)
			reports.GET("/calendars", scheduledReports.ListCalendars)
			reports.POST("/calendars", manage, scheduledReports.CreateCalendar)
			reports.GET("/calendars/:id", scheduledReports.GetCalendar)
			reports.PUT("/calendars/:id", manage, scheduledReports.UpdateCalendar)
			reports.DELETE("/calendars/:id", manage, scheduledReports.DeleteCalendar)
			reports.GET("/templates", scheduledReports.ListTemplates)
			reports.POST("/templates", manage, scheduledReports.CreateTemplate)
			reports.GET("/templates/:id", scheduledReports.GetTemplate)
			reports.PUT("/templates/:id", manage, scheduledReports.UpdateTemplate)
			reports.DELETE("/templates/:id", manage, scheduledReports.DeleteTemplate)
			reports.POST("/templates/:id/preview", scheduledReports.PreviewTemplate)
			reports.POST("/templates/:id/run", manage, scheduledReports.RunTemplate)
			reports.POST("/preview", manage, scheduledReports.Preview)
			reports.GET("/schedules", scheduledReports.ListSchedules)
			reports.POST("/schedules", manage, scheduledReports.CreateSchedule)
			reports.GET("/schedules/:id", scheduledReports.GetSchedule)
			reports.PUT("/schedules/:id", manage, scheduledReports.UpdateSchedule)
			reports.DELETE("/schedules/:id", manage, scheduledReports.DeleteSchedule)
			reports.POST("/schedules/:id/run", manage, scheduledReports.RunSchedule)
			reports.GET("/jobs", scheduledReports.ListJobs)
			reports.GET("/jobs/:id", scheduledReports.GetJob)
			reports.GET("/archive", scheduledReports.ListArchive)
			reports.GET("/archive/:id", scheduledReports.GetArchive)
			reports.GET("/archive/:id/files/:format", scheduledReports.DownloadArchive)
			reports.POST("/archive/:id/link", scheduledReports.ArchiveLink)
			reports.DELETE("/archive/:id", manage, scheduledReports.DeleteArchive)
		}
		// The signed link in a report email: no session, the token is the
		// authorization (it names one file and expires).
		api.GET("/reports/download/:token", scheduledReports.Download)

		// Recipe management — operator loads a named set of (tag, value) pairs
		// in one shot to the PLCs. Scoped to the caller's organization.
		recipesHandler := handlers.NewRecipesHandler(database, mqttClient)
		recipes := api.Group("/recipes")
		recipes.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Recipes))
		{
			recipes.GET("", recipesHandler.List)
			recipes.POST("", middleware.RequirePermission(database, middleware.PermManageRecipes), recipesHandler.Create)
			recipes.GET("/:id", recipesHandler.Get)
			recipes.PUT("/:id", middleware.RequirePermission(database, middleware.PermManageRecipes), recipesHandler.Update)
			recipes.DELETE("/:id", middleware.RequirePermission(database, middleware.PermManageRecipes), recipesHandler.Delete)
			// Load: any authenticated org member can trigger; the run is
			// audited with the actor's user_id + username for accountability.
			// Loading a recipe publishes a whole batch of setpoints to the
			// PLC — the same act as POST /tags/:id/write, with more of the
			// plant behind it — and had no check of any kind. Gated on the same
			// permission, so one decision covers both ways of commanding an
			// output rather than leaving the back door open.
			recipes.POST("/:id/load",
				middleware.RequirePermission(database, middleware.PermWriteTags),
				recipesHandler.Load)
			recipes.GET("/:id/runs", recipesHandler.Runs)
		}

		// Synoptics — SCADA mimic pages. Reads open to any org member
		// (operators view the live plant); writes restricted to admins
		// (the designer is an engineering task).
		// Named trend views: any member saves and opens; author or admin changes.
		trendViewsHandler := handlers.NewTrendViewsHandler(database)
		trendViews := api.Group("/trend-views")
		trendViews.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			trendViews.GET("", trendViewsHandler.List)
			trendViews.POST("", trendViewsHandler.Save)
			trendViews.DELETE("/:id", trendViewsHandler.Delete)
		}

		// The mobile app (docs/modules/MOBILE.md): the caller's own Web Push devices
		// and preferences, and their favorite tags and machines.
		pushHandler := handlers.NewPushHandler(pushService)
		pushGroup := api.Group("/push")
		pushGroup.Use(middleware.RequireAuth)
		{
			pushGroup.GET("/config", pushHandler.Config)
			pushGroup.GET("/subscriptions", pushHandler.List)
			pushGroup.POST("/subscriptions", pushHandler.Subscribe)
			pushGroup.DELETE("/subscriptions/:id", pushHandler.Unsubscribe)
			pushGroup.POST("/unsubscribe", pushHandler.UnsubscribeEndpoint)
			pushGroup.POST("/test", pushHandler.Test)
			pushGroup.GET("/preferences", pushHandler.GetPreferences)
			pushGroup.PUT("/preferences", pushHandler.PutPreferences)
		}
		favoritesHandler := handlers.NewFavoritesHandler(database)
		favorites := api.Group("/favorites")
		favorites.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			favorites.GET("", favoritesHandler.List)
			favorites.POST("", favoritesHandler.Add)
			favorites.PUT("/order", favoritesHandler.Reorder)
			favorites.DELETE("/:id", favoritesHandler.Delete)
		}

		synopticsHandler := handlers.NewSynopticsHandler(database)
		synoptics := api.Group("/synoptics")
		synoptics.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			synoptics.GET("", synopticsHandler.List)
			synoptics.GET("/:id", synopticsHandler.Get)
			synoptics.POST("", middleware.RequireRole(models.RoleAdmin), synopticsHandler.Create)
			synoptics.PUT("/:id", middleware.RequireRole(models.RoleAdmin), synopticsHandler.Update)
			synoptics.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), synopticsHandler.Delete)
		}

		// Equipment templates: which tags of a unit play which role, and its
		// synoptic drawn from that (internal/equipment). The Edifici/BMS
		// pack's "equipment" module: the synoptic it draws is an ordinary one
		// and stays readable with the module off.
		equipmentHandler := handlers.NewEquipmentHandler(database)
		equipmentGrp := api.Group("/equipment")
		equipmentGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Equipment))
		{
			equipmentGrp.GET("/templates", equipmentHandler.Templates)
			equipmentGrp.POST("/match", equipmentHandler.Match)
			equipmentGrp.POST("/synoptic", middleware.RequireRole(models.RoleAdmin), equipmentHandler.Synoptic)
		}

		// The Utility pack (docs/modules/UTILITY.md): remote sites (grid), water
		// districts with their balance and minimum night flow (water), PV
		// plants with their performance (renewables), and the water and
		// renewables equipment libraries. Each module gates its own routes.
		utilityHandler := handlers.NewUtilityHandler(database, calcHandler)
		utilityHandler.Current = redisCurrent(redisClient)
		utilityHandler.Arrivals = arrivals
		utilityHandler.EvaluateNight = func(ctx context.Context, d *utility.District, night time.Time) (handlers.MNFResult, error) {
			return evaluateNight(ctx, database, d, night)
		}
		utilityGrp := api.Group("/utility")
		utilityGrp.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			sitesGrp := utilityGrp.Group("/sites", middleware.RequireModule(database, modules.Grid))
			sitesGrp.GET("", utilityHandler.Sites)

			waterTemplates := handlers.NewEquipmentHandlerFor(database, equipment.PackWater)
			waterGrp := utilityGrp.Group("/water", middleware.RequireModule(database, modules.Water))
			waterGrp.GET("/districts", utilityHandler.ListDistricts)
			waterGrp.POST("/districts", middleware.RequireRole(models.RoleAdmin), utilityHandler.CreateDistrict)
			waterGrp.GET("/districts/:did", utilityHandler.GetDistrict)
			waterGrp.PUT("/districts/:did", middleware.RequireRole(models.RoleAdmin), utilityHandler.UpdateDistrict)
			waterGrp.DELETE("/districts/:did", middleware.RequireRole(models.RoleAdmin), utilityHandler.DeleteDistrict)
			waterGrp.GET("/districts/:did/balance", utilityHandler.Balance)
			waterGrp.GET("/districts/:did/mnf", utilityHandler.Nights)
			waterGrp.POST("/districts/:did/mnf/evaluate", middleware.RequireRole(models.RoleAdmin), utilityHandler.EvaluateNightNow)
			waterGrp.POST("/pump-efficiency", middleware.RequireRole(models.RoleAdmin), utilityHandler.PumpEfficiency)
			waterGrp.GET("/templates", waterTemplates.Templates)
			waterGrp.POST("/templates/match", waterTemplates.Match)
			waterGrp.POST("/templates/synoptic", middleware.RequireRole(models.RoleAdmin), waterTemplates.Synoptic)

			pvTemplates := handlers.NewEquipmentHandlerFor(database, equipment.PackRenewables)
			pvGrp := utilityGrp.Group("/pv", middleware.RequireModule(database, modules.Renewables))
			pvGrp.GET("/plants", utilityHandler.ListPlants)
			pvGrp.POST("/plants", middleware.RequireRole(models.RoleAdmin), utilityHandler.CreatePlant)
			pvGrp.GET("/plants/:pid", utilityHandler.GetPlant)
			pvGrp.PUT("/plants/:pid", middleware.RequireRole(models.RoleAdmin), utilityHandler.UpdatePlant)
			pvGrp.DELETE("/plants/:pid", middleware.RequireRole(models.RoleAdmin), utilityHandler.DeletePlant)
			pvGrp.GET("/plants/:pid/performance", utilityHandler.Performance)
			pvGrp.GET("/templates", pvTemplates.Templates)
			pvGrp.POST("/templates/match", pvTemplates.Match)
			pvGrp.POST("/templates/synoptic", middleware.RequireRole(models.RoleAdmin), pvTemplates.Synoptic)
		}
		go runNightFlowJob(database, nightFlowNode)

		// The Unified Namespace explorer and the machines' state (core):
		// docs/adr/0001-unified-namespace.md, services/core-api/uns_explorer.go.
		unsGrp := api.Group("/uns")
		unsGrp.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			unsGrp.GET("/tree", getUNSTree(redisClient))
			unsGrp.GET("/node", getUNSNode(database, redisClient))
			unsGrp.GET("/machines/:id/state", getMachineState(database))
			unsGrp.PUT("/machines/:id/state", middleware.RequireRole(models.RoleAdmin), putMachineState(database))
		}

		// Shifts (turni): definizione + assegnazione operatori + detection
		// turno corrente. Le rotte di lettura sono accessibili a chiunque
		// sia autenticato (utili sia per admin che per operatore), le
		// scritture sono ristrette a admin.
		shiftsHandler := handlers.NewShiftsHandler(database)
		shifts := api.Group("/shifts")
		shifts.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Shifts))
		{
			shifts.GET("", shiftsHandler.List)
			shifts.GET("/current", shiftsHandler.Current)
			shifts.POST("", middleware.RequirePermission(database, middleware.PermManageShifts), shiftsHandler.Create)
			shifts.PUT("/:id", middleware.RequirePermission(database, middleware.PermManageShifts), shiftsHandler.Update)
			shifts.DELETE("/:id", middleware.RequirePermission(database, middleware.PermManageShifts), shiftsHandler.Delete)
			shifts.GET("/:id/assignments", shiftsHandler.ListAssignments)
			shifts.POST("/:id/assignments", middleware.RequirePermission(database, middleware.PermManageShifts), shiftsHandler.CreateAssignment)
			shifts.DELETE("/assignments/:aid", middleware.RequirePermission(database, middleware.PermManageShifts), shiftsHandler.DeleteAssignment)
		}

		// Custom KPIs (metriche di produzione definite dall'operatore).
		// Lettura per tutti gli autenticati (i KPI custom appaiono nella
		// dashboard di chiunque), scritture admin-only.
		customKPIsHandler := handlers.NewCustomKPIsHandler(database)
		customKPIs := api.Group("/custom-kpis")
		customKPIs.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.KPIs))
		{
			customKPIs.GET("", customKPIsHandler.List)
			customKPIs.POST("", middleware.RequireRole(models.RoleAdmin), customKPIsHandler.Create)
			customKPIs.PUT("/:id", middleware.RequireRole(models.RoleAdmin), customKPIsHandler.Update)
			customKPIs.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), customKPIsHandler.Delete)
		}

		// Maintenance windows (finestre di manutenzione programmata).
		// Lettura per chiunque sia autenticato (la dashboard mostra il
		// badge "manutenzione in corso"), scritture admin-only. Quando
		// una finestra è attiva il notifier silenzia email/Telegram.
		maintenanceHandler := handlers.NewMaintenanceHandler(database)
		maintenance := api.Group("/maintenance")
		maintenance.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Maintenance))
		{
			maintenance.GET("", maintenanceHandler.List)
			maintenance.POST("", middleware.RequireRole(models.RoleAdmin), maintenanceHandler.Create)
			maintenance.PUT("/:id", middleware.RequireRole(models.RoleAdmin), maintenanceHandler.Update)
			maintenance.DELETE("/:id", middleware.RequireRole(models.RoleAdmin), maintenanceHandler.Delete)
		}

		// OEE (Overall Equipment Effectiveness) — la metrica regina della
		// produzione. Lampante in dashboard come card grande; calcolato
		// con fallback euristici così funziona out-of-the-box, e diventa
		// "vero" quando admin configura i tag di produzione via System.
		oeeHandler := handlers.NewOEEHandler(database)
		oeeGrp := api.Group("/oee")
		oeeGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.OEE))
		{
			oeeGrp.GET("", oeeHandler.Snapshot)
			oeeGrp.GET("/history", oeeHandler.History)
			// Test pre-config: verifica che un tag sia adatto al ruolo
			// (running BOOL o counter monotono) prima che l'admin salvi.
			oeeGrp.GET("/test-tag/:id", oeeHandler.TestTag)
			// Profiles CRUD — admin-only sulle scritture. La lettura è
			// per tutti gli autenticati (la dashboard renderizza la lista).
			oeeGrp.GET("/profiles", oeeHandler.ListProfiles)
			oeeGrp.GET("/profiles/:id/history", oeeHandler.ProfileHistory)
			oeeGrp.POST("/profiles", middleware.RequireRole(models.RoleAdmin), oeeHandler.CreateProfile)
			oeeGrp.PUT("/profiles/:id", middleware.RequireRole(models.RoleAdmin), oeeHandler.UpdateProfile)
			oeeGrp.DELETE("/profiles/:id", middleware.RequireRole(models.RoleAdmin), oeeHandler.DeleteProfile)

			// Storico persistente — query del rollup orario/giornaliero
			// salvato dal cron worker. Range time-bounded; default ultime
			// 24h se non specificato.
			oeeHistoryHandler := handlers.NewOEEHistoryHandler(database, oeeHandler)
			oeeGrp.GET("/history-v2", oeeHistoryHandler.History)
			// Matrice "OEE per turno × giorno" — aggregata da oee_history
			// con join sui turni. Funziona dopo che il cron ha popolato
			// le ore con shift_id stampato.
			oeeGrp.GET("/by-shift", oeeHistoryHandler.ByShift)

			// Loss tree + Pareto cause + MTBF/MTTR. Popolato in automatico
			// dal cron worker (PopulateLossEvents).
			lossesHandler := handlers.NewLossesHandler(database)
			oeeGrp.GET("/loss-tree", lossesHandler.LossTree)
			oeeGrp.GET("/loss-categories", lossesHandler.ListCategories)
			oeeGrp.GET("/profiles/:id/reliability", lossesHandler.MTBFMTTR)

			// Alert rules — admin definisce "OEE Linea A < 70% per 60min →
			// email warning". Valutate dal cron worker ogni 5 minuti.
			alertsHandler := handlers.NewAlertsHandler(database, notifDispatcher)
			oeeGrp.GET("/alert-rules", alertsHandler.List)
			oeeGrp.POST("/alert-rules", middleware.RequireRole(models.RoleAdmin), alertsHandler.Create)
			oeeGrp.PUT("/alert-rules/:id", middleware.RequireRole(models.RoleAdmin), alertsHandler.Update)
			oeeGrp.DELETE("/alert-rules/:id", middleware.RequireRole(models.RoleAdmin), alertsHandler.Delete)

			// Gerarchia Site → Area → Profile con rollup multi-livello.
			oeeGrp.GET("/hierarchy", oeeHandler.Hierarchy)

			// Export CSV — report professionali scaricabili.
			exportHandler := handlers.NewOEEExportHandler(database, oeeHandler, oeeHistoryHandler, lossesHandler)
			exportPerm := middleware.RequirePermission(database, middleware.PermExportData)
			oeeGrp.GET("/export/history.csv", exportPerm, exportHandler.ExportHistoryCSV)
			oeeGrp.GET("/export/by-shift.csv", exportPerm, exportHandler.ExportByShiftCSV)
			oeeGrp.GET("/export/losses.csv", exportPerm, exportHandler.ExportLossTreeCSV)
			oeeGrp.GET("/export/profiles.csv", exportPerm, exportHandler.ExportProfilesCSV)
		}

		// Cron worker OEE: ogni ora salva snapshot per profilo; a
		// mezzanotte UTC aggrega in snapshot giornaliero. Ogni 5 minuti
		// valuta le alert rules. Goroutine dedicata, niente cron lib.
		go runOEECronWorker(database, oeeHandler, notifDispatcher)

		// The machines' state, OEE and shift on the namespace (_state, _oee).
		if unsClient != nil {
			startMachineEvents(database, quietPublisher{unsClient}, redisClient, oeeHandler)
		}

		// The Energia pack (internal/energy, docs/modules/ENERGY.md): meter tree and
		// balance, carriers and factors, tariffs, EnPIs and baselines, CO₂,
		// the quarter-hour peak forecast. Its jobs (energy_daily, the peak
		// alarm, the …/_energy summaries) run on the active server and skip
		// the organizations that switched the module off.
		energyService := newEnergyService(database, haNode)
		if unsClient != nil {
			energyService.Pub = unsClient
		}
		go energyService.Start(context.Background())
		energyHandler := handlers.NewEnergyHandler(energyService)
		energyGrp := api.Group("/energy")
		energyGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.Energy))
		{
			energyGrp.GET("/meta", energyHandler.Meta)
			energyGrp.GET("/settings", energyHandler.GetSettings)
			energyGrp.PUT("/settings", middleware.RequireRole(models.RoleAdmin), energyHandler.PutSettings)
			energyGrp.GET("/meters", energyHandler.ListMeters)
			energyGrp.POST("/meters", middleware.RequireRole(models.RoleAdmin), energyHandler.CreateMeter)
			energyGrp.GET("/meters/:id", energyHandler.GetMeter)
			energyGrp.PUT("/meters/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.UpdateMeter)
			energyGrp.DELETE("/meters/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.DeleteMeter)
			energyGrp.GET("/meters/:id/profile", energyHandler.Profile)
			energyGrp.GET("/balance", energyHandler.Balance)
			energyGrp.GET("/dashboard", energyHandler.Dashboard)
			energyGrp.GET("/co2", energyHandler.CO2)
			energyGrp.GET("/co2/export", energyHandler.CO2Export)
			energyGrp.GET("/factors", energyHandler.ListFactors)
			energyGrp.PUT("/factors", middleware.RequireRole(models.RoleAdmin), energyHandler.SaveFactor)
			energyGrp.DELETE("/factors/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.DeleteFactor)
			energyGrp.GET("/tariffs", energyHandler.ListTariffs)
			energyGrp.POST("/tariffs", middleware.RequireRole(models.RoleAdmin), energyHandler.CreateTariff)
			energyGrp.PUT("/tariffs/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.UpdateTariff)
			energyGrp.DELETE("/tariffs/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.DeleteTariff)
			energyGrp.GET("/variables", energyHandler.ListVariables)
			energyGrp.POST("/variables", middleware.RequireRole(models.RoleAdmin), energyHandler.CreateVariable)
			energyGrp.PUT("/variables/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.UpdateVariable)
			energyGrp.DELETE("/variables/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.DeleteVariable)
			energyGrp.GET("/variables/:id/values", energyHandler.VariableValues)
			energyGrp.PUT("/variables/:id/values", middleware.RequireRole(models.RoleAdmin), energyHandler.PutVariableValues)
			energyGrp.GET("/enpis", energyHandler.ListEnPIs)
			energyGrp.POST("/enpis", middleware.RequireRole(models.RoleAdmin), energyHandler.CreateEnPI)
			energyGrp.PUT("/enpis/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.UpdateEnPI)
			energyGrp.DELETE("/enpis/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.DeleteEnPI)
			energyGrp.GET("/enpis/:id/series", energyHandler.EnPISeries)
			energyGrp.GET("/baselines", energyHandler.ListBaselines)
			energyGrp.POST("/baselines", middleware.RequireRole(models.RoleAdmin), energyHandler.CreateBaseline)
			energyGrp.GET("/baselines/:id", energyHandler.GetBaseline)
			energyGrp.PUT("/baselines/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.UpdateBaseline)
			energyGrp.DELETE("/baselines/:id", middleware.RequireRole(models.RoleAdmin), energyHandler.DeleteBaseline)
			energyGrp.POST("/baselines/:id/refit", middleware.RequireRole(models.RoleAdmin), energyHandler.RefitBaseline)
			energyGrp.GET("/baselines/:id/cusum", energyHandler.BaselineCusum)
			energyGrp.GET("/peaks", energyHandler.Peaks)
			energyGrp.GET("/peaks/forecast", energyHandler.Forecast)
			energyGrp.POST("/backfill", middleware.RequireRole(models.RoleAdmin), energyHandler.Backfill)
		}
		// The outbound policy of the connectors and webhooks
		// (internal/netguard): outbound_block_private, read again every
		// 30 s so a change made on another core-api applies here.
		go netguard.Watch(context.Background(), database, 30*time.Second)
		// Custom fields and the item master (docs/modules/CUSTOM_FIELDS.md): before
		// the MES and the CMMS, whose records carry them.
		registerCustomFields(router, database)
		// The MES-lite: orders, downtime, SPC, traceability, ERP (docs/modules/MES.md).
		registerMES(router, database)
		// GS1 identification: GTIN, lot labels with QR codes (docs/modules/GS1.md).
		registerGS1(router, database)
		// ISA-88 batch control on the MES's orders and lots (docs/modules/BATCH.md).
		registerBatch(router, database, reportService)
		// Production scheduling with the Gantt (docs/modules/SCHEDULING.md).
		registerScheduling(router, database)
		// Advanced buildings: HVAC fault detection, the CMMS
		// (docs/modules/BUILDINGS.md, docs/modules/CMMS.md).
		registerBuildings(router, database, mqttClient, haNode)
		// Booked resources: made ready before each booking, their services
		// charged (docs/modules/RESOURCES.md).
		registerResources(router, database, mqttClient, haNode)
		// Supervisory interlocks and start/stop sequences (docs/modules/SEQUENCES.md).
		registerSequences(router, database, mqttClient, redisClient, haNode)
		// Time programs, calendars and scenes on points of any protocol (docs/modules/AUTOMATION.md).
		registerAutomation(router, database, haNode)
		// Tenant billing, occupancy, special systems (docs/modules/TENANT_BILLING.md,
		// OCCUPANCY.md, SPECIAL_SYSTEMS.md).
		registerTenantsOccupancySpecial(router, database, haNode)
		// Bulk engineering: templates, EDE, Project Haystack (docs/modules/ENGINEERING.md).
		registerEngineering(router, database, mqttClient)
		// Shift logbook and sequence of events (docs/modules/SHIFT_LOG.md, docs/modules/SOE.md).
		registerShiftLogSOE(router, database, haNode)
		// The Compliance pack: audit trail, signatures, retention, HACCP
		// (docs/modules/COMPLIANCE.md).
		registerCompliance(router, database, authService, redisClient)
		registerQualityLabor(router, database, haNode)      // non-conformities, CAPA, operator labor (docs/modules/QUALITY_NC.md, docs/modules/LABOR.md)
		registerAssessment(router, database, reportService) // NIS2 / IEC 62443 assessments, Sicurezza OT pack (docs/modules/ASSESSMENT.md)
		// NIS2 incidents and the SIEM export, Sicurezza OT pack (docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md).
		registerNIS2(router, database, reportService, haNode)
		// OT asset inventory, vulnerabilities, zones and conduits (docs/modules/OT_ASSETS.md).
		registerOTAssets(router, database, mqttClient, reportService)
		registerOTIDSRisk(router, database, reportService) // passive IDS and risk assessment (docs/modules/OT_IDS.md, docs/modules/OT_RISK.md)
		// OpenEdge as a BACnet/IP device and an OPC UA server (docs/modules/PROTOCOL_SERVERS.md).
		registerProtocolServers(router, database, mqttClient, redisClient)

		// Dashboard overview — un singolo endpoint che aggrega tutto
		// quello che la pagina dashboard mostra (system / alarms / gateways
		// / operations / activity timeline / KPI / OEE). Refresh ogni 30s.
		dashboardHandler := handlers.NewDashboardHandler(database)
		dashboardHandler.OEE = oeeHandler
		dashboardHandler.Redis = redisClient
		dashboard := api.Group("/dashboard")
		dashboard.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			dashboard.GET("/overview", dashboardHandler.Overview)
		}

		// History endpoints (PostgreSQL-based)
		history := api.Group("/history")
		history.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			history.GET("", historyHandler.Query)
			// The trend chart draws several tags on one axis, so it asks for
			// them together. It has always called this path; until now nothing
			// answered, and selecting a tag produced a 404 and an empty graph.
			history.POST("/batch", historyHandler.BatchQuery)
			// The trend as an Excel workbook: samples, or buckets with min/max.
			history.POST("/export.xlsx", middleware.RequirePermission(database, middleware.PermExportData), historyHandler.ExportXLSX)
			history.GET("/stats", historyHandler.GetTagStats)
			history.GET("/events", historyHandler.QueryEvents)
			history.GET("/data-range", historyHandler.GetDataRange)
		}

		// AI-Ops endpoints (read-only, consumed by Paperclip agents)
		aiopsHandler := handlers.NewAIopsHandler(database)
		aiops := api.Group("/aiops")
		aiops.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			aiops.GET("/summary", aiopsHandler.GetOrgSummary)
			aiops.GET("/anomalies", aiopsHandler.GetTagAnomalies)
			aiops.GET("/alarms/digest", aiopsHandler.GetAlarmDigest)
		}

		// Audit endpoints
		audit := api.Group("/audit")
		audit.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			// Who did what, and when. Readable by every account in the tenant
			// until now, which makes the audit trail a directory of colleagues'
			// activity rather than a control.
			audit.GET("/logs",
				middleware.RequirePermission(database, middleware.PermViewAudit),
				auditHandler.GetAuditLogs)
			audit.GET("/actions",
				middleware.RequirePermission(database, middleware.PermViewAudit),
				auditHandler.GetAuditActions)
		}

		// API keys for edge-to-cloud authentication (org admin only)
		apiKeysHandler := handlers.NewAPIKeysHandler(database)
		orgAPIKeys := api.Group("/organizations/:id/api-keys")
		orgAPIKeys.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin), middleware.RequireOrgParam("id"))
		{
			orgAPIKeys.POST("", apiKeysHandler.Create)
			orgAPIKeys.GET("", apiKeysHandler.List)
			orgAPIKeys.DELETE("/:key_id", apiKeysHandler.Revoke)
		}

		// Edge installer — generates a ready-to-run ZIP for edge deployment (org admin only)
		installerHandler := handlers.NewEdgeInstallerHandler(database)
		orgEdge := api.Group("/organizations/:id")
		// The ZIP carries the gateway's MQTT credentials, so the org-ownership
		// check stays. RequirePermission replaces the blanket admin gate: admins
		// still pass, and a commissioning engineer can be given the task without
		// being made an administrator of the whole tenant.
		orgEdge.Use(middleware.RequireAuth,
			middleware.RequirePermission(database, middleware.PermDownloadInstaller),
			middleware.RequireOrgParam("id"))
		{
			orgEdge.GET("/edge-installer", installerHandler.Download)
			// The boxes installed for this organization. Needed to assign a
			// gateway to one: the assignment is by id, and without this there
			// is no way to know which id.
			edgeAgentsHandler := handlers.NewEdgeAgentsHandler(database)
			orgEdge.GET("/edge-agents", edgeAgentsHandler.List)
			// Renaming a box, changing what it polls, and removing it change
			// who reads which PLC. Administrators only.
			orgEdge.PUT("/edge-agents/:agentId",
				middleware.RequireRole(models.RoleAdmin), edgeAgentsHandler.Update)
			orgEdge.DELETE("/edge-agents/:agentId",
				middleware.RequireRole(models.RoleAdmin), edgeAgentsHandler.Delete)
		}

		// MQTT logins for an organization's external systems (SCADA, Node-RED,
		// MES): read-only on the broker, one per system, revocable.
		orgMQTT := api.Group("/organizations/:id/mqtt-clients")
		orgMQTT.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin), middleware.RequireOrgParam("id"))
		{
			orgMQTT.GET("/:clientId/password", mqttClientsHandler.Reveal)
			orgMQTT.GET("", mqttClientsHandler.List)
			orgMQTT.POST("", mqttClientsHandler.Create)
			orgMQTT.POST("/:clientId/rotate", mqttClientsHandler.Rotate)
			orgMQTT.POST("/:clientId/enabled", mqttClientsHandler.SetEnabled)
			orgMQTT.POST("/:clientId/write", mqttClientsHandler.SetWrite)
			orgMQTT.DELETE("/:clientId", mqttClientsHandler.Delete)
		}

		// Forwards: the organization's tag values sent to brokers of its own
		// (a MES, an energy platform), by engine-historian. Outbound only.
		forwardsHandler := handlers.NewMQTTForwardsHandler(database, mqttClient)
		orgForwards := api.Group("/organizations/:id/mqtt-forwards")
		orgForwards.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin), middleware.RequireOrgParam("id"))
		{
			orgForwards.GET("", forwardsHandler.List)
			orgForwards.POST("", forwardsHandler.Create)
			orgForwards.POST("/test", forwardsHandler.Test)
			orgForwards.PUT("/:fid", forwardsHandler.Update)
			orgForwards.DELETE("/:fid", forwardsHandler.Delete)
		}

		// User invites — org admins create one-time invite links for new members.
		invitesHandler := handlers.NewInvitesHandler(database, redisClient)
		orgInvites := api.Group("/organizations/:id/invites")
		orgInvites.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin), middleware.RequireOrgParam("id"))
		{
			orgInvites.POST("", invitesHandler.Create)
		}
		// Public auth endpoints — no JWT required.
		publicAuth := api.Group("/auth")
		publicAuth.POST("/accept-invite", middleware.LoginRateLimit(), invitesHandler.AcceptInvite)
		publicAuth.POST("/forgot-password", middleware.LoginRateLimit(), authHandler.ForgotPassword)
		publicAuth.POST("/reset-password", middleware.LoginRateLimit(), authHandler.ResetPassword)
		publicAuth.POST("/mfa/verify", middleware.LoginRateLimit(), authHandler.MFAVerify)
		// Enrolment at login, for an organization that requires MFA.
		publicAuth.POST("/mfa/enroll/start", middleware.LoginRateLimit(), authHandler.MFAEnrollStart)
		publicAuth.POST("/mfa/enroll/finish", middleware.LoginRateLimit(), authHandler.MFAEnrollFinish)
		// Single sign-on over OpenID Connect (docs/modules/SSO.md): the
		// browser's redirect and callback are public; the identity
		// provider's logout URL needs the session.
		ssoHandler := handlers.NewSSOHandler(database, authService)
		publicAuth.GET("/sso/:provider/login", middleware.LoginRateLimit(), ssoHandler.Login)
		publicAuth.GET("/sso/:provider/callback", ssoHandler.Callback)
		api.GET("/auth/sso-logout", middleware.RequireAuth, ssoHandler.LogoutURL)

		// Fleet and RBAC — shared handler instance.
		fleetHandler := handlers.NewFleetHandler(database, mqttClient, redisClient)

		// Edge heartbeat status + webhook management — org admin or global admin.
		webhooksHandler := handlers.NewWebhooksHandler(database)
		orgMgmt := api.Group("/organizations/:id")
		orgMgmt.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin), middleware.RequireOrgParam("id"))
		{
			orgMgmt.GET("/edge-status", invitesHandler.EdgeStatus)
			orgMgmt.GET("/webhooks", webhooksHandler.List)
			orgMgmt.POST("/webhooks", webhooksHandler.Create)
			orgMgmt.DELETE("/webhooks/:webhook_id", webhooksHandler.Delete)

			// OTA edge updates and restart (publishes MQTT sys/update|restart/{org_id}).
			orgMgmt.POST("/edge-restart", fleetHandler.RestartEdge)
			orgMgmt.POST("/edge-update", fleetHandler.UpdateEdge)

			// The organization's identity provider (OpenID Connect).
			orgMgmt.GET("/sso", ssoHandler.GetConfig)
			orgMgmt.PUT("/sso", ssoHandler.PutConfig)
			orgMgmt.DELETE("/sso", ssoHandler.DeleteConfig)
			orgMgmt.POST("/sso/test", ssoHandler.TestConfig)
		}

		// Fleet status (global admin only — spans all orgs).
		fleetGlobal := api.Group("/fleet")
		fleetGlobal.Use(middleware.RequireAuth, middleware.RequireGlobalAdmin())
		{
			fleetGlobal.GET("/status", fleetHandler.GetFleetStatus)
		}

		// User permissions RBAC (admin only).
		users.GET("/:id/permissions", fleetHandler.GetUserPermissions)
		users.PUT("/:id/permissions", fleetHandler.UpdateUserPermissions)

		// Edge config pull endpoint — authenticated via API key, not JWT.
		// Edge managers call this on startup to get their gateway config + MQTT creds.
		edgeConfigHandler := handlers.NewEdgeConfigHandler(database)
		edge := api.Group("/edge")
		edge.Use(middleware.RequireAPIKey(database))
		{
			edge.GET("/config", edgeConfigHandler.Get)
		}

		// WebSocket endpoints
		api.GET("/ws/realtime", middleware.WebSocketAuth, middleware.RequireAuth, middleware.OrganizationContext(), realtimeHandler.HandleRealtime)

		// i3X Access API (CESMII standard) – read/write industrial data via
		// a vendor-neutral REST interface compatible with CESMII i3X v1 spec.
		i3xHandler := handlers.NewI3XHandler(database, mqttClient, redisClient)
		i3x := api.Group("/i3x/v1")
		i3x.Use(middleware.RequireAuth, middleware.OrganizationContext())
		{
			i3x.GET("/equipment", i3xHandler.ListEquipment)
			i3x.GET("/equipment/:id", i3xHandler.GetEquipment)
			i3x.GET("/equipment/:id/properties", i3xHandler.ListEquipmentProperties)
			i3x.GET("/equipment/:id/properties/:propId", i3xHandler.GetEquipmentProperty)

			i3x.GET("/properties", i3xHandler.ListProperties)
			i3x.GET("/properties/:id", i3xHandler.GetProperty)
			// Commanding an output: the same write-tags permission as POST
			// /tags/:id/write and recipe loads, on top of the i3X write flag.
			i3x.PUT("/properties/:id/value",
				middleware.RequirePermission(database, middleware.PermWriteTags),
				i3xHandler.WritePropertyValue)

			i3x.GET("/alarms", i3xHandler.ListAlarms)
			i3x.GET("/alarms/history", i3xHandler.ListAlarmHistory)

			i3x.GET("/equipment/:id/children", i3xHandler.GetEquipmentChildren)
			i3x.GET("/properties/:id/history", i3xHandler.GetPropertyHistory)
			i3x.POST("/properties/values", i3xHandler.BatchReadProperties)
			i3x.POST("/alarms/:id/acknowledge", i3xHandler.AcknowledgeAlarm)
		}

		// Security Center endpoints
		securityHandler := handlers.NewSecurityHandler(database)
		secGrp := api.Group("/security")
		secGrp.Use(middleware.RequireAuth)
		{
			secGrp.GET("/overview", securityHandler.Overview)
			secGrp.GET("/events", securityHandler.Events)
			secGrp.GET("/compliance", securityHandler.Compliance)
		}

		// Infrastructure overview (admin only)
		infraHandler := handlers.NewInfrastructureHandler(database)
		infraGrp := api.Group("/infrastructure")
		infraGrp.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin))
		{
			infraGrp.GET("", infraHandler.List)
		}

		// OTA release management
		updatesH := handlers.NewUpdatesHandler(database)
		api.GET("/releases", middleware.RequireAuth, updatesH.ListReleases)
		api.POST("/releases", middleware.RequireAuth, updatesH.CreateRelease)
		api.GET("/releases/fleet", middleware.RequireAuth, updatesH.GetFleetUpdateStatus)
		// Org admin update endpoints
		orgUpdates := api.Group("/organizations/:id")
		orgUpdates.Use(middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin))
		{
			orgUpdates.GET("/update", updatesH.GetPendingUpdate)
			orgUpdates.POST("/approve-update", updatesH.ApproveUpdate)
		}
		// Edge agent endpoints.
		//
		// Authenticated with the box's API key, not with a user's JWT. They sat
		// behind RequireAuth, which parses the Bearer token as a JWT — and the
		// only thing that calls them sends an API key. All three answered 401
		// to every box that ever ran, which is why no installation has ever
		// shown a heartbeat or picked up an OTA update.
		edgeUpdate := api.Group("/edge")
		edgeUpdate.Use(middleware.RequireAPIKey(database))
		{
			edgeUpdate.GET("/update-check", updatesH.EdgeUpdateCheck)
			edgeUpdate.POST("/update-status", updatesH.EdgeUpdateStatus)
			edgeUpdate.POST("/heartbeat", healthH.EdgeHeartbeat)
		}

		// Detailed health diagnostics (authenticated)
		api.GET("/health/detailed", middleware.RequireAuth, healthH.Detailed)
		api.GET("/db/stats", middleware.RequireAuth, middleware.RequireRole(models.RoleAdmin), healthH.DBStats)

	}

	// Swagger — enabled only when SWAGGER_ENABLED=true (never in production)
	if os.Getenv("SWAGGER_ENABLED") == "true" {
		router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
		log.Println("[WARNING] Swagger UI is enabled — disable in production (SWAGGER_ENABLED=true)")
	}

	// Prometheus metrics endpoint — scraped by Prometheus every 15s.
	//
	// The container port is published on the host, so "protected by network
	// policy" was not true in the default compose: anyone reachable on :8081
	// could read runtime internals and per-route traffic volumes. When
	// METRICS_TOKEN is set the endpoint requires it as a bearer token; it is
	// left open otherwise so existing Prometheus setups keep scraping.
	router.GET("/metrics", middleware.MetricsAuth(), gin.WrapH(promhttp.Handler()))

	// Start background DB metrics collector (updates gauges every minute).
	telemetry.StartDBMetricsCollector(database)

	// Hand ageing and compression to TimescaleDB where it is available, on the
	// configured window (internal/db/retention.go), at every start so that the
	// policies always match the setting.
	if days, err := db.ApplyHistorianRetention(context.Background(), database); err != nil {
		slog.Error("history retention left as it is: the configured window could not be read", "error", err)
	} else {
		slog.Info("history retention applied", "days", days)
	}
	db.StartHistorianRetentionWorker(database)
	db.StartOAuthCleanupWorker(database)

	// Start InfluxDB v2 push connector (no-op if influx_enabled=false in settings).
	influxWriter = connectors.NewInfluxDBConnector(database)

	// Health check endpoints (unauthenticated — probed by Docker / load balancers)
	router.GET("/health", healthH.Live)
	router.GET("/ready", healthH.Ready)
	// Active/standby: 200 on the active server, 503 on the standby, for
	// keepalived and load balancers (docs/deploy/HIGH_AVAILABILITY.md).
	router.GET("/health/ha", haHandler.Role)

	// Start server with graceful shutdown
	port := getEnv("PORT", "8080")
	srv := &http.Server{
		Addr:    ":" + port,
		Handler: router,
	}

	// Start server in a goroutine
	go func() {
		log.Printf("Starting server on port %s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	// Wait for interrupt signal for graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")

	// Give outstanding requests 30 seconds to complete
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exited")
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

// GatewayHealthStatus represents the health status cached in Redis
type GatewayHealthStatus struct {
	Status   string `json:"status"`    // "online" or "offline"
	LastSeen int64  `json:"last_seen"` // Unix timestamp in milliseconds
}

// handleGatewayHealthUpdate processes gateway health status updates from MQTT
// Topics: sys/health/{gateway_id}
// Payload: "online" or "offline"
// parseHealthPayload reads a status off sys/health/{id}; see
// gatewayhealth.ParsePayload, which engine-historian shares.
func parseHealthPayload(payload []byte) (string, bool) {
	return gatewayhealth.ParsePayload(payload)
}

func handleGatewayHealthUpdate(topic string, payload []byte, redisClient *redis.Client, db *sql.DB) {
	log.Printf("[HEALTH] Received health update - topic: %s, payload: %s", topic, string(payload))

	// Both shapes, for as long as a rollout takes. Drivers are updated one
	// container at a time, so the same broker carries sys/health/{gateway} and
	// sys/health/{org}/{gateway} at once; understanding only the newer one
	// would show every not-yet-updated gateway as never having reported, which
	// looks exactly like a plant that has gone dark.
	orgID, gatewayID, ok := topics.ParseHealth(topic)
	if !ok {
		log.Printf("Invalid health topic format: %s", topic)
		return
	}

	status, ok := parseHealthPayload(payload)
	if !ok {
		log.Printf("Invalid health status payload: %s", string(payload))
		return
	}

	// The organization is the part of the topic the broker checks: a gateway
	// reports only under its own.
	if orgID > 0 && db != nil {
		if err := gatewayOfOrg(context.Background(), db, gatewayID, orgID); err != nil {
			log.Printf("[HEALTH] %s ignored: %v", topic, err)
			return
		}
	}

	// Data freshness gates the dot the inventory paints: a driver that is
	// connected to the broker but whose device has not sent anything within
	// its stale_after_minutes is shown offline. Otherwise every gateway
	// looks alive from the link alone and nobody notices a silent device.
	// New gateways get a grace period of one stale window from creation.
	if status == gatewayhealth.StatusOnline && db != nil {
		var staleMin sql.NullFloat64
		var refAgeMin sql.NullFloat64
		qerr := db.QueryRowContext(context.Background(), `
			SELECT (g.connection_config->>'stale_after_minutes')::float,
			       EXTRACT(EPOCH FROM (NOW() - COALESCE(
			           (SELECT MAX(h.time) FROM tag_history h
			            JOIN tags t ON t.id = h.tag_id
			            WHERE t.gateway_id = g.id AND h.value IS NOT NULL),
			           g.created_at))) / 60
			FROM gateways g WHERE g.id = $1`, gatewayID,
		).Scan(&staleMin, &refAgeMin)
		if qerr != nil {
			log.Printf("[HEALTH] could not check data freshness of gateway %d: %v", gatewayID, qerr)
		} else if staleMin.Valid && staleMin.Float64 > 0 && refAgeMin.Valid && refAgeMin.Float64 >= staleMin.Float64 {
			log.Printf("[HEALTH] gateway %d driver online but no data for %.0f min (limit %.0f): reporting offline",
				gatewayID, refAgeMin.Float64, staleMin.Float64)
			status = gatewayhealth.StatusOffline
		}
	}

	// The database first: Redis is a cache the UI paints a dot from, and it is
	// optional. What decides whether anyone is TOLD the gateway is down has to
	// survive a Redis that is not running.
	if db != nil {
		if _, dbErr := db.ExecContext(context.Background(),
			`UPDATE gateways SET health_status = $2, health_reported_at = NOW() WHERE id = $1`,
			gatewayID, status); dbErr != nil {
			log.Printf("[HEALTH] could not record status of gateway %d: %v", gatewayID, dbErr)
		}
	}

	if redisClient == nil {
		log.Printf("[HEALTH] Redis client is nil, cannot cache health status")
		return
	}

	// Create health status structure
	healthStatus := GatewayHealthStatus{
		Status:   status,
		LastSeen: time.Now().UnixMilli(),
	}

	// Store in Redis with key: gateway_health:{gateway_id}
	// No expiration - status persists until updated
	statusJSON, err := json.Marshal(healthStatus)
	if err != nil {
		log.Printf("Error marshaling health status for gateway %d: %v", gatewayID, err)
		return
	}

	key := fmt.Sprintf("gateway_health:%d", gatewayID)
	if err := redisClient.Set(key, string(statusJSON), 0); err != nil {
		log.Printf("Error storing health status for gateway %d: %v", gatewayID, err)
		return
	}

	log.Printf("Gateway %d health status updated: %s", gatewayID, status)
}

// handleDataUpdate processes tag data updates from MQTT
// Payload: TagPayload JSON
func handleDataUpdate(topic string, payload []byte, redisClient *redis.Client) {
	if redisClient == nil {
		return
	}

	var update models.TagPayload

	if err := json.Unmarshal(payload, &update); err != nil {
		// Only log verbose error if needed, avoiding spam
		return
	}

	if update.TagID == 0 {
		return
	}
	// The tag must be the topic's, and the organization is the tag's, not
	// what the payload says.
	if owners != nil {
		t, ok := owners.Check(update.TagID, topic)
		if !ok {
			rejectedLive.Add(1)
			return
		}
		update.OrgID = t.OrgID
		if fixed, err := json.Marshal(update); err == nil {
			payload = fixed
		}
	}

	// Engineering-unit conversion now happens in the driver, once, so that the
	// historian and the alarm engine see the same units as this cache does.
	// (They did not: the historian subscribes to the values itself and stored the
	// raw value, so a scaled tag's trend and its gauge disagreed, and alarm
	// thresholds typed in engineering units were compared against raw counts.)
	//
	// This branch remains for drivers that have not been updated yet. The
	// containers come down through OTA independently of this service, so for
	// the length of a rollout both kinds of publisher are on the broker at
	// once, and the flag is the only thing telling them apart — a value in bar
	// and the same number in raw counts are both plausible readings.
	//
	// It can be deleted once no unflagged publisher remains in the field.
	if cfg, ok := scalingCache.Load(update.TagID); ok && !update.EUScaled {
		update.Value = scaling.Apply(update.Value, cfg.(scaling.Config))
		update.EUScaled = true
		// Re-encode the payload with the scaled value so Redis/WS get EU data.
		if scaled, err := json.Marshal(update); err == nil {
			payload = scaled
		}
	}

	// 3. InfluxDB v2 push (if enabled in global_settings). Every sample is
	// history, whatever its age, so this comes before the ordering check.
	if influxWriter != nil {
		influxWriter.Write(update.TagID, update.OrgID, "", update.Value, update.Quality, update.Timestamp)
	}

	// A sample older than the current value (a batch of past readings, a late
	// message) is history only: it must not replace what the screens show.
	// When it arrived, and the time it carries: the remote sites view.
	arrivals.Observe(update.TagID, update.Timestamp)
	key := fmt.Sprintf("realtime:%d", update.TagID)
	if olderThanStored(redisClient, key, update.Timestamp) {
		return
	}

	// 1. Store in Redis for "Current Value" endpoints
	// Cache for 24h or indefinite? 0 = no expire
	if err := redisClient.Set(key, string(payload), 0); err != nil {
		log.Printf("Error storing realtime value for tag %d: %v", update.TagID, err)
	}

	// 2. Publish to Redis Channel for WebSockets
	// Channel: realtime_updates:{org_id}
	// If OrgID is 0 (missing), we can't route efficiently.
	// But driver-modbus NOW includes OrgID.
	if update.OrgID > 0 {
		channel := fmt.Sprintf("realtime_updates:%d", update.OrgID)
		if err := redisClient.Publish(channel, string(payload)); err != nil {
			log.Printf("Error publishing realtime update for org %d: %v", update.OrgID, err)
		}
	}

	// 4. Digital Twin shadow — persistent last-known-value with no TTL.
	// Written on every live MQTT update; survives edge going offline.
	// GET /api/tags/:id/shadow reads this key, falling back to tag_history.
	shadowKey := fmt.Sprintf("tag_shadow:%d", update.TagID)
	shadowPayload, _ := json.Marshal(map[string]interface{}{
		"tag_id":  update.TagID,
		"value":   update.Value,
		"quality": update.Quality,
		"ts":      update.Timestamp,
		"source":  "live",
	})
	if err := redisClient.Set(shadowKey, string(shadowPayload), 0); err != nil {
		log.Printf("Error storing tag shadow for tag %d: %v", update.TagID, err)
	}
}

// olderThanStored reports whether the current value under key was taken
// after ts. A device that sends hours of readings in one message, or a
// message that arrives late, carries samples older than what is already on
// screen: written over it, they made the current value jump back in time.
// Without a time on either side it answers false (the old behaviour).
func olderThanStored(redisClient *redis.Client, key string, ts int64) bool {
	if ts <= 0 {
		return false
	}
	cur, err := redisClient.Get(key)
	if err != nil || cur == "" {
		return false
	}
	var stored struct {
		Ts int64 `json:"ts"`
	}
	if json.Unmarshal([]byte(cur), &stored) != nil {
		return false
	}
	return stored.Ts > ts
}

// handleAlarmEvent processes alarm state changes from MQTT drivers.
// Beyond persisting the event, it fans the same event out to the
// notification dispatcher so configured channels (email, Telegram, ...)
// can reach the operator out-of-band.
func handleAlarmEvent(topic string, payload []byte, db *sql.DB) {
	log.Printf("[ALARM] Received event - topic: %s", topic)

	if db == nil {
		log.Printf("[ALARM] Database is nil, cannot store event")
		return
	}

	var event struct {
		// EventID is the alarm_events row the publisher already wrote (edge
		// drivers persist through their own DB connection). 0/absent means the
		// publisher expects core-api to persist the event itself.
		EventID        int     `json:"event_id"`
		TagID          int     `json:"tag_id"`
		DefinitionID   int     `json:"definition_id"`
		Status         string  `json:"status"` // "ACTIVE", "CLEARED"
		AlarmType      string  `json:"alarm_type"`
		Severity       string  `json:"severity"`
		Message        string  `json:"message"`
		ValueAtTrigger float64 `json:"value_at_trigger"`
		Threshold      float64 `json:"threshold"`
		TagAlias       string  `json:"tag_alias"`
		Timestamp      int64   `json:"timestamp"`
	}

	if err := json.Unmarshal(payload, &event); err != nil {
		log.Printf("[ALARM] Failed to parse payload: %v", err)
		return
	}

	eventTime := time.UnixMilli(event.Timestamp)
	ref, err := resolveAlarmRef(context.Background(), db, topic, event.TagID, event.DefinitionID, event.EventID)
	if err != nil {
		log.Printf("[ALARM] event on %s ignored: %v", topic, err)
		return
	}
	event.DefinitionID = ref.definitionID
	// alarmID is the alarm_events row this event refers to, whoever wrote it.
	insertedID := ref.eventID

	// Two kinds of publishers land on sys/alarms and they must be persisted
	// differently:
	//   • edge drivers (internal/alarms.Manager) already INSERT the ACTIVE row
	//     and UPDATE it on CLEARED using their own DB connection — they carry
	//     event_id > 0. Writing here as well would duplicate every alarm row,
	//     so we skip straight to the notification/webhook fan-out.
	//   • external or legacy publishers send no event_id (0): nothing persisted
	//     the event yet, so keep the original behaviour and write it here.
	if event.EventID == 0 {
		if event.Status == "ACTIVE" {
			err := db.QueryRow(`
				INSERT INTO alarm_events
					(tag_id, definition_id, status, alarm_type, severity, message, value_at_trigger, trigger_time)
				VALUES
					($1, NULLIF($2, 0), $3, $4, $5, $6, $7, $8)
				RETURNING id
			`, event.TagID, event.DefinitionID, "ACTIVE", event.AlarmType, event.Severity, event.Message, event.ValueAtTrigger, eventTime).
				Scan(&insertedID)
			if err != nil {
				log.Printf("[ALARM] Failed to insert trigger event: %v", err)
			}
		} else if event.Status == "CLEARED" {
			id, err := clearAlarm(context.Background(), db, event.TagID, event.DefinitionID, event.AlarmType, eventTime)
			if err != nil {
				log.Printf("[ALARM] Failed to update clear event: %v", err)
			}
			insertedID = id
		}
	}

	// The alarm workflow (ISA-18.2): is the alarm's point shelved, out of
	// service or suppressed by design? Then nobody is notified of it now;
	// otherwise its escalation starts. A clear stops the escalation.
	flow := workflow.Raised{Annunciated: true}
	if alarmFlow != nil && insertedID > 0 {
		fctx, fcancel := context.WithTimeout(context.Background(), 10*time.Second)
		var ferr error
		switch event.Status {
		case "ACTIVE":
			flow, ferr = alarmFlow.OnRaised(fctx, insertedID)
		case "CLEARED":
			flow, ferr = alarmFlow.OnCleared(fctx, insertedID)
		}
		fcancel()
		if ferr != nil {
			log.Printf("[ALARM] workflow of alarm %d: %v", insertedID, ferr)
			flow = workflow.Raised{Annunciated: true}
		}
	}
	announced := flow.Hidden == "" && flow.Annunciated

	// Fan-out to email / Telegram / ... — non-blocking; the dispatcher
	// runs the actual send in a goroutine and applies its own rate-
	// limiting + severity filter. Tag alias falls back to a synthetic
	// "tag #<id>" so the notification is still readable when the driver
	// didn't include the alias.
	if notifDispatcher != nil && announced {
		alias := event.TagAlias
		if alias == "" {
			alias = fmt.Sprintf("tag #%d", event.TagID)
		}
		notifDispatcher.Dispatch(notifications.Event{
			AlarmID: insertedID,
			// DefinitionID identifies the alarm rule and is stable across the
			// ACTIVE → CLEARED pair, so channels can correlate them (PagerDuty
			// needs it to resolve the incident it opened).
			DefinitionID: event.DefinitionID,
			TagAlias:     alias,
			Severity:     event.Severity,
			Status:       event.Status,
			Threshold:    event.Threshold,
			Value:        event.ValueAtTrigger,
			Description:  event.Message,
			OccurredAt:   eventTime.UTC(),
		})
	}

	// Deliver webhook events for alarm.active / alarm.cleared to all
	// subscribed org webhooks. Resolve org_id from tag→gateway join;
	// failures are logged but never block the alarm pipeline.
	go func() {
		var orgID int
		if err := db.QueryRow(
			// Gateways have no org_id: the organization is the site's. This
			// asked for g.org_id, failed on every alarm, and no alarm webhook
			// was ever delivered.
			`SELECT s.org_id FROM tags t JOIN gateways g ON t.gateway_id = g.id
			 JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id WHERE t.id = $1`,
			event.TagID,
		).Scan(&orgID); err != nil {
			log.Printf("[ALARM] webhook: could not resolve org for tag %d: %v", event.TagID, err)
			return
		}
		transition := alarms.ActRaise
		if event.Status == "CLEARED" {
			transition = alarms.ActClear
		}
		ev := &uns.AlarmEvent{
			EventID: insertedID, TagID: event.TagID, Status: event.Status, Previous: previousAlarmState(event.Status),
			AlarmType: event.AlarmType, Severity: event.Severity, Message: event.Message,
			Value: floatPtr(event.ValueAtTrigger), Threshold: floatPtr(event.Threshold), Ts: eventTime.UnixMilli(),
			State: flow.State, PreviousState: flow.Previous, Transition: transition, Priority: flow.Priority,
			DefinitionID: event.DefinitionID,
		}
		publishAlarmTransition(orgID, ev)
		publishAlarmRealtime(orgID, ev)
		whEvent := "alarm.active"
		if event.Status == "CLEARED" {
			whEvent = "alarm.cleared"
		}
		handlers.DeliverWebhookEvent(db, orgID, whEvent, map[string]interface{}{
			"alarm_id":         insertedID,
			"tag_id":           event.TagID,
			"tag_alias":        event.TagAlias,
			"status":           event.Status,
			"severity":         event.Severity,
			"message":          event.Message,
			"value_at_trigger": event.ValueAtTrigger,
			"threshold":        event.Threshold,
			"occurred_at":      eventTime.UTC(),
		})
	}()
}

// handleWriteCommand handles write commands from external sources (cloud, mobile apps, etc.)
func handleWriteCommand(topic string, payload []byte, db *sql.DB, mqttClient *mqtt.Client, via string) {
	log.Printf("[WRITE CMD] Received write command on topic: %s", topic)
	log.Printf("[WRITE CMD] Payload: %s", string(payload))

	// Parse the topic: sys/write/{orgID}/{site}/{area}/{gateway}/{tagAlias}
	// OR: {prefix}/.../{tagAlias} (legacy format)
	parts := strings.Split(topic, "/")
	if len(parts) < 2 {
		log.Printf("[WRITE CMD] Invalid topic format, ignoring")
		return
	}

	// Extract tag alias (last part)
	tagAlias := parts[len(parts)-1]
	log.Printf("[WRITE CMD] Tag alias: %s", tagAlias)

	// Resolve the organization from the topic: sys/write/{orgID}/...
	//
	// The org segment used to be parsed and thrown away while the tag was
	// looked up by alias across every tenant, so a publisher on one org's
	// topic could drive another org's PLC if the two happened to share a tag
	// alias. This writes to industrial equipment, so an unresolvable org
	// fails closed rather than falling back to a global lookup.
	if len(parts) < 3 || parts[0] != "sys" || parts[1] != "write" {
		log.Printf("[WRITE CMD] REJECTED: unexpected topic layout %q (want sys/write/{org_id}/...)", topic)
		return
	}
	orgID, err := strconv.Atoi(parts[2])
	if err != nil || orgID <= 0 {
		log.Printf("[WRITE CMD] REJECTED: topic %q carries no valid organization id", topic)
		return
	}

	// Parse the payload - support multiple formats
	// Format 1: {"value": x, "timestamp": y}
	// Format 2 (legacy): {"v": x, "ts": y}
	// Format 3: {"value": x} (timestamp optional)
	var writeRequest struct {
		Value     interface{} `json:"value,omitempty"`
		V         interface{} `json:"v,omitempty"` // Legacy format
		Timestamp int64       `json:"timestamp,omitempty"`
		TS        int64       `json:"ts,omitempty"` // Legacy format
	}

	if err := json.Unmarshal(payload, &writeRequest); err != nil {
		log.Printf("[WRITE CMD] Failed to parse payload: %v", err)
		return
	}

	// Extract value (try both "value" and "v" for legacy support)
	value := writeRequest.Value
	if value == nil {
		value = writeRequest.V
	}

	if value == nil {
		log.Printf("[WRITE CMD] No value found in payload")
		return
	}

	log.Printf("[WRITE CMD] Write value: %v (type: %T)", value, value)

	// Query database to find tag details
	var tag struct {
		ID        int
		GatewayID int
		Code      string
		DataType  string
	}

	// First try to find by exact alias match (case-insensitive), restricted to
	// the organization named in the topic. ORDER BY keeps the target stable
	// when an org has the same alias on more than one gateway (QueryRow would
	// otherwise pick whatever the planner returned first).
	query := `
		SELECT t.id, t.gateway_id, t.code, t.data_type
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE LOWER(t.alias) = LOWER($1) AND s.org_id = $2
		ORDER BY t.id
		LIMIT 1
	`

	err = db.QueryRow(query, tagAlias, orgID).Scan(&tag.ID, &tag.GatewayID, &tag.Code, &tag.DataType)
	if err != nil {
		if err == sql.ErrNoRows {
			log.Printf("[WRITE CMD] Tag not found with alias: %s", tagAlias)

			// Try with unslugified alias (replace - with space and vice versa)
			unslugified := strings.ReplaceAll(tagAlias, "-", " ")
			slugified := strings.ReplaceAll(strings.ToLower(tagAlias), " ", "-")

			// Try slugified version
			err = db.QueryRow(query, slugified, orgID).Scan(&tag.ID, &tag.GatewayID, &tag.Code, &tag.DataType)
			if err != nil {
				// Try unslugified version
				err = db.QueryRow(query, unslugified, orgID).Scan(&tag.ID, &tag.GatewayID, &tag.Code, &tag.DataType)
				if err != nil {
					log.Printf("[WRITE CMD] Tag not found with slugified/unslugified alias either")
					return
				}
			}
			log.Printf("[WRITE CMD] Found tag with slugified alias: %s", slugified)
		} else {
			log.Printf("[WRITE CMD] Database error: %v", err)
			return
		}
	}

	log.Printf("[WRITE CMD] Found tag - ID: %d, Gateway: %d, Code: %s, Type: %s",
		tag.ID, tag.GatewayID, tag.Code, tag.DataType)

	issuedAt := writeRequest.Timestamp
	if issuedAt <= 0 {
		issuedAt = writeRequest.TS
	}
	_ = sendWrite(db, mqttClient, writeTarget{ID: tag.ID, GatewayID: tag.GatewayID, Code: tag.Code, DataType: tag.DataType},
		value, issuedAt, via, orgID, topic)
}

// writeTarget is the tag a write goes to.
type writeTarget struct {
	ID        int
	GatewayID int
	Code      string
	DataType  string
	// QuietFailure leaves the audit of a write that fails to the caller (one
	// that tries again at every round).
	QuietFailure bool
}

// sendWrite checks a write the way every other path does (the gateway takes
// writes, the value fits the tag) and hands it to the tag's driver on
// cmd/write/{gateway}, auditing it. issuedAt (ms, 0 for none) is when the
// caller issued it, so a write that sat in a queue upstream expires like any
// other.
func sendWrite(db *sql.DB, mqttClient *mqtt.Client, tag writeTarget, value interface{}, issuedAt int64, via string, orgID int, topic string) error {
	auditFailure := func(details map[string]interface{}) {
		if !tag.QuietFailure {
			audit.LogSystem(db, fmt.Sprintf("%s:org-%d", via, orgID), audit.Entry{Action: "tag.write", Success: false, Details: details})
		}
	}
	// Convert the engineering-unit value the caller sent into what the device
	// expects, exactly as the web UI, recipes and i3X do. This path used to
	// skip it, so "50" for a tag scaled 0..27648 → 0..100 reached the register
	// as 50: the machine at 0.2% while every screen said 50%.
	if gerr := handlers.GatewayAcceptsWrites(context.Background(), db, tag.GatewayID, tag.Code); gerr != nil {
		log.Printf("[WRITE CMD] REJECTED tag %d: %v", tag.ID, gerr)
		return gerr
	}
	// No person can sign here (MQTT, a rule, the namespace, Sparkplug): a
	// tag whose writes need an electronic signature is refused, and the
	// refusal audited as any other.
	if handlers.Signatures.WriteNeedsSignature(context.Background(), orgID, tag.ID) {
		err := errors.New("writes to this tag need an electronic signature (Compliance pack): write it from the OpenEdge interface")
		log.Printf("[WRITE CMD] REJECTED tag %d: %v", tag.ID, err)
		auditFailure(map[string]interface{}{
			"org_id": orgID, "tag_id": tag.ID, "code": tag.Code, "value": value, "via": via, "topic": topic, "error": err.Error()})
		return err
	}
	deviceValue, scaleErr := handlers.ToDeviceValue(context.Background(), db, tag.ID, value)
	if scaleErr != nil {
		log.Printf("[WRITE CMD] REJECTED tag %d: %v", tag.ID, scaleErr)
		return scaleErr
	}
	// The interlocks protecting the tag (docs/modules/SEQUENCES.md).
	if ierr := handlers.CheckInterlocks(context.Background(), tag.ID, value, fmt.Sprintf("%s:org-%d", via, orgID)); ierr != nil {
		log.Printf("[WRITE CMD] REJECTED tag %d: %v", tag.ID, ierr)
		auditFailure(map[string]interface{}{
			"org_id": orgID, "tag_id": tag.ID, "code": tag.Code, "value": value, "via": via, "topic": topic, "error": ierr.Error()})
		return ierr
	}

	// The command keeps the moment the caller issued it, when the caller said
	// so, so a write that sat in a queue upstream expires like any other.
	cmd := models.NewWriteCommand(tag.ID, tag.Code, deviceValue, tag.DataType)
	if issuedAt > 0 {
		cmd.IssuedAt = normalizeMillis(issuedAt)
	}

	cmdPayload, err := json.Marshal(cmd)
	if err != nil {
		log.Printf("[WRITE CMD] Failed to marshal command: %v", err)
		return err
	}

	// cmd/write/{gateway} is the topic every driver listens on. This used to
	// publish on sys/command/write/{gateway}, which only the OPC UA driver
	// subscribed to: an external write to an S7, Modbus or MQTT gateway was
	// logged here as sent and went nowhere.
	driverTopic := fmt.Sprintf("cmd/write/%d", tag.GatewayID)
	// Who wrote what, as for the API's writes: no user here, so the source.
	source := fmt.Sprintf("%s:org-%d", via, orgID)
	details := map[string]interface{}{
		"tag_id": tag.ID, "code": tag.Code, "data_type": tag.DataType, "value": value,
		"gateway_id": tag.GatewayID, "via": via, "topic": topic,
	}
	if err := mqttClient.Publish(driverTopic, string(cmdPayload)); err != nil {
		log.Printf("[WRITE CMD] Failed to publish to driver: %v", err)
		details["error"] = err.Error()
		auditFailure(details)
		return err
	}
	audit.LogSystem(db, source, audit.Entry{Action: "tag.write", Success: true, Details: details})

	log.Printf("[WRITE CMD] Successfully sent write command to driver on topic: %s, payload: %s", driverTopic, string(cmdPayload))
	return nil
}

// startBackupScheduler runs a background goroutine that checks for scheduled backups
func startBackupScheduler(backupHandler *handlers.BackupHandler) {
	ticker := time.NewTicker(1 * time.Hour) // Check every hour
	defer ticker.Stop()

	log.Println("[BACKUP-SCHEDULER] Started - checking every hour")

	for range ticker.C {
		// The error is already logged, audited and notified inside; what must
		// not happen again is what happened here before, which was discarding
		// it entirely and leaving the scheduler looking like it had succeeded.
		if err := backupHandler.RunScheduledBackup(); err != nil {
			log.Printf("[BACKUP-SCHEDULER] backup failed: %v", err)
		}
	}
}

// gatewayAnnouncer turns a gateway going down into the same kind of message an
// alarm produces, on the same channels.
//
// It exists so internal/gatewayhealth never has to know that notifications
// exist: what decides and what delivers stay apart, and the watcher can be
// tested without a broker.
type gatewayAnnouncer struct{ d *notifications.Dispatcher }

func (a gatewayAnnouncer) GatewayDown(gatewayID int, name, reason string) {
	a.dispatch("critical", fmt.Sprintf("Gateway %q NON RAGGIUNGIBILE — %s. "+
		"I dati di questo gateway non stanno più arrivando.", name, reason), gatewayID)
}

func (a gatewayAnnouncer) GatewayUp(gatewayID int, name string) {
	a.dispatch("info", fmt.Sprintf("Gateway %q di nuovo raggiungibile.", name), gatewayID)
}

func (a gatewayAnnouncer) dispatch(severity, description string, gatewayID int) {
	if a.d == nil {
		return
	}
	a.d.Dispatch(notifications.Event{
		AlarmID: 0, // synthetic: there is no row in alarm_events
		// The channels render this field as the subject line, so it carries
		// what is broken rather than a tag that does not exist here.
		TagAlias:    fmt.Sprintf("sistema/gateway/%d", gatewayID),
		Severity:    severity,
		Status:      "ACTIVE",
		Description: description,
		OccurredAt:  time.Now().UTC(),
		OrgID:       0,
	})
}

// dbAnnouncer carries a database problem to the operator's channels.
type dbAnnouncer struct{ d *notifications.Dispatcher }

func (a dbAnnouncer) Problem(key, severity, message string) {
	a.dispatch(severity, "ACTIVE", key, message)
}

func (a dbAnnouncer) Resolved(key string) {
	a.dispatch("info", "CLEARED", key, "Rientrato: "+key)
}

func (a dbAnnouncer) dispatch(severity, status, key, description string) {
	if a.d == nil {
		return
	}
	a.d.Dispatch(notifications.Event{
		AlarmID:     0, // synthetic: there is no row in alarm_events
		TagAlias:    "sistema/database/" + key,
		Severity:    severity,
		Status:      status,
		Description: description,
		OccurredAt:  time.Now().UTC(),
		OrgID:       0,
	})
}

// getCloudMQTTPrefix retrieves the cloud MQTT prefix from system settings
// Uses the same prefix configured for Cloud Sync (cloud_mqtt_topic)
// Extracts the prefix from the topic (e.g. "sorical/data/" -> "sorical")
// Returns empty string if cloud sync is disabled or no topic is configured
func getCloudMQTTPrefix(db *sql.DB) string {
	// Check if cloud sync is enabled
	var cloudSyncEnabled string
	err := db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_sync_enabled'").Scan(&cloudSyncEnabled)
	if err != nil || cloudSyncEnabled != "true" {
		log.Printf("[CLOUD MQTT] Cloud sync disabled, cloud write subscription skipped")
		return ""
	}

	// Get the cloud MQTT topic (e.g. "sorical/data/" or "sorical/spBv1.0/")
	var cloudTopic string
	err = db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_topic'").Scan(&cloudTopic)
	if err != nil {
		log.Printf("[CLOUD MQTT] No cloud topic configured, cloud write subscription skipped: %v", err)
		return ""
	}

	if cloudTopic == "" {
		log.Printf("[CLOUD MQTT] Cloud topic is empty, cloud write subscription skipped")
		return ""
	}

	// Extract prefix from topic (e.g. "sorical/data/" -> "sorical")
	// Split by "/" and take the first part
	parts := strings.Split(strings.Trim(cloudTopic, "/"), "/")
	if len(parts) == 0 {
		log.Printf("[CLOUD MQTT] Invalid cloud topic format, cloud write subscription skipped")
		return ""
	}

	prefix := parts[0]
	log.Printf("[CLOUD MQTT] Using prefix from cloud topic: '%s' (from topic: '%s')", prefix, cloudTopic)
	return prefix
}

// CloudMQTTConfig holds the cloud broker connection settings
type CloudMQTTConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	Prefix   string
}

// getCloudMQTTConfig retrieves all cloud MQTT settings from system settings
// Returns the configuration if cloud sync is enabled, otherwise returns nil
func getCloudMQTTConfig(db *sql.DB) *CloudMQTTConfig {
	// Check if cloud sync is enabled
	var cloudSyncEnabled string
	err := db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_sync_enabled'").Scan(&cloudSyncEnabled)
	if err != nil || cloudSyncEnabled != "true" {
		return nil
	}

	// Get all cloud MQTT settings
	var host, username, password, topic string
	var port int

	err = db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_host'").Scan(&host)
	if err != nil {
		return nil
	}

	err = db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_port'").Scan(&port)
	if err != nil {
		port = 1883 // Default port
	}

	err = db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_username'").Scan(&username)
	if err != nil {
		username = ""
	}

	err = db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_password'").Scan(&password)
	if err != nil {
		password = ""
	}

	err = db.QueryRow("SELECT value FROM global_settings WHERE key = 'cloud_mqtt_topic'").Scan(&topic)
	if err != nil || topic == "" {
		return nil
	}

	// Extract prefix from topic
	parts := strings.Split(strings.Trim(topic, "/"), "/")
	if len(parts) == 0 {
		return nil
	}

	return &CloudMQTTConfig{
		Host:     host,
		Port:     port,
		Username: username,
		Password: password,
		Prefix:   parts[0],
	}
}

// runOEECronWorker è la goroutine che alimenta oee_history. Tick "minuto
// uno" di ogni ora: salva snapshot orario per ogni profilo abilitato +
// rollup fabbrica. A mezzanotte UTC: aggrega snapshot giornaliero.
//
// Idempotente via UNIQUE(profile_id, bucket_start, bucket_size) — se il
// servizio riparte dopo un crash, il replay non duplica righe.
//
// Niente cron expression / libreria esterna: il pattern "wake up al
// prossimo minuto:zero" è 10 righe di ticker e basta per l'uso.
func runOEECronWorker(db *sql.DB, oee *handlers.OEEHandler, dispatcher *notifications.Dispatcher) {
	log.Println("[OEE-CRON] worker started")

	// Wait until next minute:00 + 5s di margine — non sovrapporci al
	// boot di altri servizi e ci diamo tempo che il DB sia stabile.
	now := time.Now().UTC()
	next := now.Truncate(time.Minute).Add(time.Minute + 5*time.Second)
	time.Sleep(time.Until(next))

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	// Recovery: al boot facciamo un primo snapshot per l'ora corrente
	// così non si aspetta fino a HH:00 prossimo.
	if err := handlers.RecordHourlySnapshot(db, oee, time.Now().UTC()); err != nil {
		log.Printf("[OEE-CRON] initial snapshot failed: %v", err)
	}

	for t := range ticker.C {
		u := t.UTC()
		// All'ora esatta (minuto 0): snapshot orario.
		if u.Minute() == 0 {
			if err := handlers.RecordHourlySnapshot(db, oee, u); err != nil {
				log.Printf("[OEE-CRON] hourly snapshot failed: %v", err)
			} else {
				log.Printf("[OEE-CRON] hourly snapshot ok @ %s", u.Format("2006-01-02 15:00"))
			}
			// Loss events: ogni ora cattura allarmi critical chiusi nelle
			// ultime 2h + maintenance setup. Idempotente.
			if err := handlers.PopulateLossEvents(db, u); err != nil {
				log.Printf("[OEE-CRON] populate loss events failed: %v", err)
			}
			// Mezzanotte UTC: aggregazione giornaliera del giorno precedente.
			if u.Hour() == 0 {
				if err := handlers.RecordDailySnapshot(db, oee, u); err != nil {
					log.Printf("[OEE-CRON] daily snapshot failed: %v", err)
				} else {
					log.Println("[OEE-CRON] daily snapshot ok")
				}
			}
		}
		// Ogni 5 minuti: valuta alert rules.
		if u.Minute()%5 == 0 {
			if err := handlers.EvaluateAlertRules(db, dispatcher, u); err != nil {
				log.Printf("[OEE-CRON] evaluate alert rules failed: %v", err)
			}
		}
	}
}

// normalizeMillis accepts a Unix timestamp in seconds or milliseconds. External
// callers send both; a seconds value read as milliseconds would date the
// command to January 1970 and it would be refused as expired every time.
func normalizeMillis(ts int64) int64 {
	if ts < 100_000_000_000 { // before 1973 in ms, i.e. this is seconds
		return ts * 1000
	}
	return ts
}

// announceForecastRisk tells the operator's channels that an alarm rule is
// forecast to trip. It is an advisory, not an alarm: no row in alarm_events,
// no definition id (a channel that deduplicates on it would merge it with the
// real alarm), and the subject says it is a forecast.
func announceForecastRisk(d *notifications.Dispatcher, n forecast.RiskNotice) {
	if d == nil {
		return
	}
	likelihood := map[string]string{
		forecast.AlmostCertain: "quasi certo",
		forecast.Likely:        "probabile",
	}[n.Risk.Likelihood]
	limit := map[string]string{
		"high": "soglia alta", "high_high": "soglia altissima",
		"low": "soglia bassa", "low_low": "soglia bassissima",
		"bool_true": "stato attivo", "bool_false": "stato non attivo",
	}[n.Risk.Type]
	desc := fmt.Sprintf("Previsione: %s raggiungerà la %s (%g) verso %s — %s.",
		n.Alias, limit, n.Risk.Value, n.Risk.At.In(time.Local).Format("02/01 15:04"), likelihood)
	if n.Risk.Message != "" {
		desc += " " + n.Risk.Message
	}
	severity := n.Risk.Severity
	if severity == "" {
		severity = "warning"
	}
	d.Dispatch(notifications.Event{
		TagAlias:    "previsione/" + n.Alias,
		Severity:    severity,
		Status:      "ACTIVE",
		Threshold:   n.Risk.Value,
		Description: desc,
		OccurredAt:  time.Now().UTC(),
		OrgID:       n.OrgID,
	})
}
