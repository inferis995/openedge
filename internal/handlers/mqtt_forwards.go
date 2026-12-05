package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/forward"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// MQTTForwardsHandler manages an organization's forwards: its tag values
// published to a broker of somebody else's (a MES, an energy platform, a
// customer), by engine-historian. Only the organization's own values go,
// optionally only some sites, areas or gateways; nothing comes back.
//
//	GET    /api/organizations/:id/mqtt-forwards
//	POST   /api/organizations/:id/mqtt-forwards
//	PUT    /api/organizations/:id/mqtt-forwards/:fid
//	DELETE /api/organizations/:id/mqtt-forwards/:fid
//	POST   /api/organizations/:id/mqtt-forwards/test     try a broker before saving
type MQTTForwardsHandler struct {
	db   *sql.DB
	mqtt MQTTClient
}

// NewMQTTForwardsHandler builds the handler.
func NewMQTTForwardsHandler(db *sql.DB, mqtt MQTTClient) *MQTTForwardsHandler {
	return &MQTTForwardsHandler{db: db, mqtt: mqtt}
}

// MQTTForward is a forward as the API shows it: never its password.
type MQTTForward struct {
	ID          int        `json:"id"`
	Name        string     `json:"name"`
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	TLS         bool       `json:"tls"`
	Username    string     `json:"username"`
	HasPassword bool       `json:"has_password"`
	ClientID    string     `json:"client_id"`
	TopicPrefix string     `json:"topic_prefix"`
	QoS         int        `json:"qos"`
	SiteIDs     []int64    `json:"site_ids"`
	AreaIDs     []int64    `json:"area_ids"`
	GatewayIDs  []int64    `json:"gateway_ids"`
	Enabled     bool       `json:"enabled"`
	CreatedBy   string     `json:"created_by"`
	Connected   bool       `json:"connected"`
	LastError   *string    `json:"last_error,omitempty"`
	Sent        int64      `json:"sent"`
	LastSentAt  *time.Time `json:"last_sent_at"`
	StatusAt    *time.Time `json:"status_at"`
}

// MQTTForwardRequest creates or changes a forward. Password: empty keeps
// the stored one on a change.
type MQTTForwardRequest struct {
	Name        string  `json:"name"`
	Host        string  `json:"host"`
	Port        int     `json:"port"`
	TLS         *bool   `json:"tls"`
	Username    string  `json:"username"`
	Password    string  `json:"password"`
	ClientID    string  `json:"client_id"`
	TopicPrefix string  `json:"topic_prefix"`
	QoS         *int    `json:"qos"`
	SiteIDs     []int64 `json:"site_ids"`
	AreaIDs     []int64 `json:"area_ids"`
	GatewayIDs  []int64 `json:"gateway_ids"`
	Enabled     *bool   `json:"enabled"`
}

func (h *MQTTForwardsHandler) org(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid organization id"})
		return 0, false
	}
	return id, true
}

// List shows the organization's forwards and how each is doing.
func (h *MQTTForwardsHandler) List(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `
		SELECT id, name, host, port, tls, username, password_enc <> '', client_id, topic_prefix, qos,
		       site_ids, area_ids, gateway_ids, enabled, created_by, connected, last_error, sent, last_sent_at, status_at
		FROM org_mqtt_forwards WHERE org_id = $1 ORDER BY id`, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the forwards"})
		return
	}
	defer func() { _ = rows.Close() }()
	out := []MQTTForward{}
	for rows.Next() {
		var f MQTTForward
		var sites, areas, gws pq.Int64Array
		if err := rows.Scan(&f.ID, &f.Name, &f.Host, &f.Port, &f.TLS, &f.Username, &f.HasPassword, &f.ClientID, &f.TopicPrefix,
			&f.QoS, &sites, &areas, &gws, &f.Enabled, &f.CreatedBy, &f.Connected, &f.LastError, &f.Sent, &f.LastSentAt, &f.StatusAt); err != nil {
			continue
		}
		f.SiteIDs, f.AreaIDs, f.GatewayIDs = orEmpty(sites), orEmpty(areas), orEmpty(gws)
		out = append(out, f)
	}
	c.JSON(http.StatusOK, out)
}

func orEmpty(a []int64) []int64 {
	if a == nil {
		return []int64{}
	}
	return a
}

// normalize checks a request and fills its defaults.
func (h *MQTTForwardsHandler) normalize(ctx context.Context, org int, r *MQTTForwardRequest) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len([]rune(r.Name)) > 100 {
		return fmt.Errorf("name: 1-100 characters (what the forward is for, e.g. MES fornitore X)")
	}
	if r.Port == 0 {
		r.Port = 8883
	}
	if r.TLS == nil {
		tls := r.Port == 8883
		r.TLS = &tls
	}
	if r.QoS == nil {
		q := 1
		r.QoS = &q
	}
	if *r.QoS != 0 && *r.QoS != 1 {
		return fmt.Errorf("qos: 0 or 1")
	}
	r.ClientID = strings.TrimSpace(r.ClientID)
	if len(r.ClientID) > 64 {
		return fmt.Errorf("client_id: at most 64 characters")
	}
	prefix, err := forward.NormalizePrefix(r.TopicPrefix)
	if err != nil {
		return err
	}
	r.TopicPrefix = prefix
	if err := checkForwardHost(ctx, h.db, r.Host, r.Port); err != nil {
		return err
	}
	r.Host = strings.TrimSpace(r.Host)
	return h.checkScope(ctx, org, r)
}

// checkScope: the filter names this organization's sites, areas and
// gateways only.
func (h *MQTTForwardsHandler) checkScope(ctx context.Context, org int, r *MQTTForwardRequest) error {
	checks := []struct {
		ids   []int64
		what  string
		query string
	}{
		{r.SiteIDs, "site", `SELECT count(*) FROM sites WHERE id = ANY($1) AND org_id = $2`},
		{r.AreaIDs, "area", `SELECT count(*) FROM areas a JOIN sites s ON s.id = a.site_id WHERE a.id = ANY($1) AND s.org_id = $2`},
		{r.GatewayIDs, "gateway", `SELECT count(*) FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			WHERE g.id = ANY($1) AND s.org_id = $2`},
	}
	for _, ch := range checks {
		if len(ch.ids) == 0 {
			continue
		}
		var n int
		if err := h.db.QueryRowContext(ctx, ch.query, pq.Array(ch.ids), org).Scan(&n); err != nil {
			return fmt.Errorf("checking the %ss: %w", ch.what, err)
		}
		if n != len(uniq(ch.ids)) {
			return fmt.Errorf("a %s in the filter is not this organization's", ch.what)
		}
	}
	return nil
}

func uniq(ids []int64) map[int64]bool {
	m := map[int64]bool{}
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// checkForwardHost refuses addresses the server must never be made to
// connect to on an organization's behalf: itself (loopback), link-local
// (cloud metadata services), unspecified, multicast; and private networks
// when the platform says so (mqtt_forward_block_private, for a shared
// server).
func checkForwardHost(ctx context.Context, db *sql.DB, host string, port int) error {
	host = strings.TrimSpace(host)
	if host == "" || strings.ContainsAny(host, " /:@") {
		return fmt.Errorf("host: a name or an address, e.g. broker.example.com")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("port: 1-65535")
	}
	blockPrivate := false
	if db != nil {
		var v string
		_ = db.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = 'mqtt_forward_block_private'`).Scan(&v)
		blockPrivate = v == "true"
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(rctx, host)
	if err != nil {
		return fmt.Errorf("host %s does not resolve: %v", host, err)
	}
	for _, ip := range ips {
		if err := forward.AllowedIP(ip.IP, blockPrivate); err != nil {
			return fmt.Errorf("host %s: %v", host, err)
		}
	}
	return nil
}

// Create adds a forward.
func (h *MQTTForwardsHandler) Create(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var r MQTTForwardRequest
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	if err := h.normalize(ctx, org, &r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	enc, err := encryptForwardPassword(r.Password)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	enabled := r.Enabled == nil || *r.Enabled
	user, _ := middleware.GetUsername(c)
	var id int
	if err := h.db.QueryRowContext(ctx, `
		INSERT INTO org_mqtt_forwards (org_id, name, host, port, tls, username, password_enc, client_id, topic_prefix, qos,
			site_ids, area_ids, gateway_ids, enabled, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id`,
		org, r.Name, r.Host, r.Port, *r.TLS, strings.TrimSpace(r.Username), enc, r.ClientID, r.TopicPrefix, *r.QoS,
		nullArray(r.SiteIDs), nullArray(r.AreaIDs), nullArray(r.GatewayIDs), enabled, user).Scan(&id); err != nil {
		log.Printf("[FORWARD] create: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the forward"})
		return
	}
	h.reload()
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// Update changes a forward; an empty password keeps the stored one.
func (h *MQTTForwardsHandler) Update(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	fid, err := strconv.Atoi(c.Param("fid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid forward id"})
		return
	}
	var r MQTTForwardRequest
	if berr := c.ShouldBindJSON(&r); berr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": berr.Error()})
		return
	}
	ctx := c.Request.Context()
	if nerr := h.normalize(ctx, org, &r); nerr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": nerr.Error()})
		return
	}
	enc := ""
	if r.Password != "" {
		if enc, err = encryptForwardPassword(r.Password); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
	}
	enabled := r.Enabled == nil || *r.Enabled
	res, err := h.db.ExecContext(ctx, `
		UPDATE org_mqtt_forwards SET name = $3, host = $4, port = $5, tls = $6, username = $7,
			password_enc = CASE WHEN $8 = '' THEN password_enc ELSE $8 END, client_id = $9, topic_prefix = $10, qos = $11,
			site_ids = $12, area_ids = $13, gateway_ids = $14, enabled = $15, updated_at = now()
		WHERE id = $1 AND org_id = $2`,
		fid, org, r.Name, r.Host, r.Port, *r.TLS, strings.TrimSpace(r.Username), enc, r.ClientID, r.TopicPrefix, *r.QoS,
		nullArray(r.SiteIDs), nullArray(r.AreaIDs), nullArray(r.GatewayIDs), enabled)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the forward"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "forward not found"})
		return
	}
	h.reload()
	c.JSON(http.StatusOK, gin.H{"id": fid})
}

// Delete removes a forward.
func (h *MQTTForwardsHandler) Delete(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	fid, err := strconv.Atoi(c.Param("fid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid forward id"})
		return
	}
	res, err := h.db.ExecContext(c.Request.Context(), `DELETE FROM org_mqtt_forwards WHERE id = $1 AND org_id = $2`, fid, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete the forward"})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "forward not found"})
		return
	}
	h.reload()
	c.Status(http.StatusNoContent)
}

// Test connects to a broker with the settings given (or a saved forward's
// password, with forward_id) and says how it went.
func (h *MQTTForwardsHandler) Test(c *gin.Context) {
	org, ok := h.org(c)
	if !ok {
		return
	}
	var r struct {
		MQTTForwardRequest
		ForwardID int `json:"forward_id"`
	}
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if r.Name == "" {
		r.Name = "test"
	}
	ctx := c.Request.Context()
	if err := h.normalize(ctx, org, &r.MQTTForwardRequest); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	password := r.Password
	if password == "" && r.ForwardID > 0 {
		var enc string
		_ = h.db.QueryRowContext(ctx, `SELECT password_enc FROM org_mqtt_forwards WHERE id = $1 AND org_id = $2`, r.ForwardID, org).Scan(&enc)
		password, _ = crypto.Decrypt(enc)
	}
	err := forward.TestConnect(&forward.Target{Host: r.Host, Port: r.Port, TLS: *r.TLS, Username: strings.TrimSpace(r.Username),
		Password: password, ClientID: r.ClientID}, 8*time.Second)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func encryptForwardPassword(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	enc, err := crypto.Encrypt(p)
	if err != nil {
		// Never stored in the clear: the server needs its key first.
		return "", fmt.Errorf("the password cannot be stored encrypted: set ENCRYPTION_KEY (32 characters) on the server (%v)", err)
	}
	return enc, nil
}

func nullArray(a []int64) interface{} {
	if len(a) == 0 {
		return nil
	}
	return pq.Array(a)
}

// reload tells engine-historian the forwards changed (it also re-reads them
// every 30 seconds).
func (h *MQTTForwardsHandler) reload() {
	if h.mqtt != nil {
		_ = h.mqtt.Publish(forward.ReloadTopic, "reload")
	}
}
