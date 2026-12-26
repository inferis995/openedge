// Package handlers — dashboard.
//
// Un singolo endpoint /api/dashboard/overview aggrega tutto quello che la
// pagina dashboard deve mostrare. Disegnato per essere richiamato ogni 30s
// dal frontend; ogni sezione è indipendente — un errore in una sotto-query
// non blocca le altre (ognuna torna zero values invece di propagare).
package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/history"
	"github.com/ralph/industrial-edge-middleware/internal/livevalue"
	"github.com/ralph/industrial-edge-middleware/internal/memo"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// DashboardHandler aggrega lo stato del sistema in una sola response.
type DashboardHandler struct {
	db        *sql.DB
	startedAt time.Time
	// OEE è opzionale: quando popolato (vedi main.go), la dashboard include
	// lo snapshot OEE corrente nel payload. Tenuto fuori dal costruttore
	// per non creare dipendenze obbligatorie tra handler.
	OEE *OEEHandler
	// Redis carries each gateway's health (gateway_health:<id>), written by
	// the drivers, and the tags' live values. Without it the gateways are
	// counted as unknown.
	Redis RedisClient
	// KPIs gives the custom KPIs, when set.
	KPIs *CustomKPIsHandler

	// inError keeps each organization's (0: every one) tags in error for a
	// few seconds: they are counted from the current value of every tag.
	inError memo.Cache[int, int]
}

// NewDashboardHandler costruisce l'handler e cattura l'uptime di processo.
func NewDashboardHandler(db *sql.DB) *DashboardHandler {
	ttl := overviewTTL()
	return &DashboardHandler{db: db, startedAt: time.Now(), inError: memo.Cache[int, int]{TTL: ttl, Stale: 5 * ttl}}
}

// DashboardOverview è la response shape consumata dal frontend.
type DashboardOverview struct {
	GeneratedAt time.Time         `json:"generated_at"`
	TZ          string            `json:"tz"` // the plant's clock, for the times
	System      SystemStatus      `json:"system"`
	Alarms      AlarmsBlock       `json:"alarms"`
	Gateways    GatewaysBlock     `json:"gateways"`
	Operations  OperationsBlock   `json:"operations"`
	Activity    []ActivityEvent   `json:"activity"`
	KPI         []KPIWidget       `json:"kpi"`
	Shift       *ShiftBlock       `json:"shift,omitempty"`
	Maintenance *MaintenanceBlock `json:"maintenance,omitempty"`
	// OEE è la "card lampante" della dashboard. In modalità "legacy" (0
	// profili) la UI mostra un'unica card; in modalità "profiles" mostra
	// rollup + griglia di card per profilo.
	OEE *OEEOverview `json:"oee,omitempty"`
	// OEEError is why there is no OEE when there should be one.
	OEEError string `json:"oee_error,omitempty"`
}

// MaintenanceBlock è il widget "manutenzione in corso" della dashboard.
// Nil se non c'è alcuna finestra attiva adesso.
type MaintenanceBlock struct {
	ID      int       `json:"id"`
	Title   string    `json:"title"`
	StartAt time.Time `json:"start_at"`
	EndAt   time.Time `json:"ends_at"`
	Reason  string    `json:"reason,omitempty"`
}

// ShiftBlock è il widget "turno corrente" della dashboard. Nil se non
// c'è alcun turno in corso (es. domenica o orario fuori da tutti i turni
// configurati).
type ShiftBlock struct {
	ShiftID     int       `json:"shift_id"`
	Name        string    `json:"name"`
	StartedAt   time.Time `json:"started_at"`
	EndsAt      time.Time `json:"ends_at"`
	TimeLeftMin int       `json:"time_left_min"`
	Operators   []string  `json:"operators"`
	// Alarms scattati durante questo turno (utile per il dashboard
	// "questo turno vs precedente"). Calcolato server-side.
	AlarmsThisShift int `json:"alarms_this_shift"`
}

// SystemStatus risponde alla domanda "è tutto su?".
type SystemStatus struct {
	Ready        bool  `json:"ready"`
	DBOk         bool  `json:"db_ok"`
	APIUptimeSec int64 `json:"api_uptime_sec"`
}

// AlarmsBlock conta gli allarmi attivi per livello + trend ultimi 7 giorni.
// Il frontend lo usa per il widget grande in alto (status bar + card allarmi).
type AlarmsBlock struct {
	ActiveByLevel map[string]int `json:"active_by_level"`
	ActiveTotal   int            `json:"active_total"`
	Last24hFired  int            `json:"last_24h_fired"`
	Trend7d       []TrendBucket  `json:"trend_7d"`
	RecentTop5    []AlarmSummary `json:"recent_top5"`
}

// AlarmSummary è un alarm event compatto per la timeline.
type AlarmSummary struct {
	ID          int64     `json:"id"`
	Severity    string    `json:"severity"`
	Status      string    `json:"status"`
	Message     string    `json:"message"`
	TriggerTime time.Time `json:"trigger_time"`
	TagAlias    string    `json:"tag_alias"`
	GatewayName string    `json:"gateway_name"`
}

// TrendBucket is a day of the plant.
type TrendBucket struct {
	Bucket time.Time `json:"bucket"` // when it began
	Date   string    `json:"date"`
	Count  int       `json:"count"`
}

// GatewaysBlock è lo stato di connettività dei PLC.
type GatewaysBlock struct {
	Online      int            `json:"online"`
	Offline     int            `json:"offline"`
	Unknown     int            `json:"unknown"`
	OfflineList []GatewayBrief `json:"offline_list"`
}

// GatewayBrief è quanto basta per mostrare un gateway in lista.
type GatewayBrief struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	DriverType string `json:"driver_type"`
}

// OperationsBlock dà un colpo d'occhio su backup / notifiche / attività operatori.
type OperationsBlock struct {
	NotifEmailEnabled    bool   `json:"notif_email_enabled"`
	NotifTelegramEnabled bool   `json:"notif_telegram_enabled"`
	NotifMinSeverity     string `json:"notif_min_severity"`
	RecipeLoads24h       int    `json:"recipe_loads_24h"`
	Writes24h            int    `json:"writes_24h"`
	Logins24h            int    `json:"logins_24h"`
}

// ActivityEvent è una riga della timeline unificata (alarms+recipes+writes+logins).
type ActivityEvent struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Title     string    `json:"title"`
	Details   string    `json:"details"`
	Severity  string    `json:"severity,omitempty"`
}

// KPIWidget is a figure shown large, with how it moved.
type KPIWidget struct {
	Key   string `json:"key"`   // stable, for the page
	Label string `json:"label"` // for people
	// Value is null when it is not known: Note says why.
	Value    *float64 `json:"value"`
	Unit     string   `json:"unit"`
	Decimals *int     `json:"decimals,omitempty"`
	Trend    string   `json:"trend"` // up, down or flat
	// DeltaPct is the difference from the period before, null when there is
	// nothing to compare with.
	DeltaPct *float64 `json:"delta_pct"`
	GoodWhen string   `json:"good_when"` // up or down: which way is good
	// Target is the threshold set for it: the most acceptable when GoodWhen
	// is down, the least when it is up. TargetMet needs a value.
	Target    *float64 `json:"target,omitempty"`
	TargetMet *bool    `json:"target_met,omitempty"`

	// Of a custom KPI: its period, how much of it is known, and why there is
	// no value (KPIFigure).
	From     *time.Time `json:"from,omitempty"`
	To       *time.Time `json:"to,omitempty"`
	Coverage *float64   `json:"coverage,omitempty"`
	Note     string     `json:"note,omitempty"`
}

// judge says whether the target is met.
func (w *KPIWidget) judge() {
	if w.Target == nil || w.Value == nil {
		return
	}
	met := *w.Value >= *w.Target
	if w.GoodWhen == "down" {
		met = *w.Value <= *w.Target
	}
	w.TargetMet = &met
}

// Overview risponde al GET. Ogni blocco è popolato indipendentemente —
// un fallimento in una query NON impedisce alle altre di tornare valori.
func (h *DashboardHandler) Overview(c *gin.Context) {
	sc := dashScopeOf(c)
	loc := h.zone(c.Request.Context(), sc)
	resp := DashboardOverview{
		GeneratedAt: time.Now().UTC(),
		TZ:          loc.String(),
		System:      h.system(),
	}
	resp.Alarms = h.alarms(c.Request.Context(), sc, loc)
	resp.Gateways = h.gateways(sc)
	resp.Operations = h.operations(sc)
	resp.Activity = h.activity(sc)
	// I KPI di sistema + i custom KPI definiti dall'utente vivono insieme
	// nella stessa lista perché l'UI li renderizza uguale. Custom KPIs
	// vengono dopo i system KPIs così l'ordine è prevedibile.
	ctx := c.Request.Context()
	resp.KPI = h.applyTargets(h.kpis(ctx, sc))
	// The blocks of vertical modules only for an organization that uses
	// them (internal/modules): the dashboard is core, their data is not.
	on := func(key string) bool { return sc.all || modules.Enabled(ctx, h.db, sc.org, key) }
	if h.KPIs != nil && on(modules.KPIs) {
		custom, err := h.KPIs.widgets(ctx, sc)
		if err != nil {
			slog.Error("dashboard: custom KPIs", "error", err)
		}
		resp.KPI = append(resp.KPI, custom...)
	}
	if on(modules.Shifts) {
		resp.Shift = h.currentShift(ctx, sc, loc)
	}
	if on(modules.Maintenance) {
		resp.Maintenance = h.currentMaintenance(sc)
	}
	if h.OEE != nil && on(modules.OEE) {
		if o, err := h.OEE.overviewFor(ctx, sc.orgPtr(), sc.plant); err != nil {
			log.Printf("[DASHBOARD] OEE: %v", err)
			resp.OEEError = err.Error()
		} else {
			resp.OEE = &o
		}
	}
	c.JSON(http.StatusOK, resp)
}

// currentMaintenance ritorna la prima finestra in corso adesso o nil.
// Solo per il widget dashboard — la pagina dedicata usa
// /api/maintenance per la lista completa.
func (h *DashboardHandler) currentMaintenance(sc dashScope) *MaintenanceBlock {
	var w MaintenanceBlock
	var reason sql.NullString
	err := h.db.QueryRow(`
		SELECT id, title, start_at, end_at, reason
		FROM maintenance_windows
		WHERE NOW() BETWEEN start_at AND end_at AND (`+sc.orgCol("org_id")+` OR org_id IS NULL)
		ORDER BY start_at LIMIT 1`,
	).Scan(&w.ID, &w.Title, &w.StartAt, &w.EndAt, &reason)
	if err != nil {
		return nil
	}
	if reason.Valid {
		w.Reason = reason.String
	}
	return &w
}

// currentShift riusa la stessa logica di ShiftsHandler.Current ma rende
// solo i campi che la dashboard mostra (nome + tempo restante + operatori
// + conteggio allarmi del turno). Nil se nessun turno è in corso.
func (h *DashboardHandler) currentShift(ctx context.Context, sc dashScope, loc *time.Location) *ShiftBlock {
	list, err := shifts.Load(ctx, h.db, sc.shifts())
	if err != nil {
		return nil
	}
	now := time.Now()
	sh, startedAt, endsAt := shifts.ActiveAtIn(list, now, loc)
	if sh == nil {
		return nil
	}
	out := &ShiftBlock{
		ShiftID:     sh.ID,
		Name:        sh.Name,
		StartedAt:   startedAt,
		EndsAt:      endsAt,
		TimeLeftMin: int(endsAt.Sub(now).Minutes()),
		Operators:   []string{},
	}

	// The people assigned on the day the shift began: a night shift is still
	// theirs after midnight.
	opsRows, err := h.db.QueryContext(ctx, `
		SELECT u.username FROM shift_assignments a
		JOIN users u ON u.id = a.user_id
		WHERE a.shift_id = $1
		  AND a.valid_from <= $2::date
		  AND (a.valid_to IS NULL OR a.valid_to >= $2::date)
		  AND `+sc.users("u.id")+`
		ORDER BY u.username`, sh.ID, startedAt.Format(time.DateOnly))
	if err == nil {
		defer opsRows.Close()
		for opsRows.Next() {
			var u string
			if err := opsRows.Scan(&u); err == nil {
				out.Operators = append(out.Operators, u)
			}
		}
	}

	// Allarmi scattati dall'inizio di questo turno.
	_ = h.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM alarm_events
		WHERE trigger_time >= $1 AND trigger_time <= $2 AND `+sc.tags("tag_id"),
		startedAt, now,
	).Scan(&out.AlarmsThisShift)

	return out
}

// zone is the clock of the organization's days and shifts, the server's when
// the dashboard is of all of them.
func (h *DashboardHandler) zone(ctx context.Context, sc dashScope) *time.Location {
	if sc.all {
		return serverZone()
	}
	return orgzone.Load(ctx, h.db, sc.org).Location(0, serverZone())
}

func (h *DashboardHandler) system() SystemStatus {
	dbOk := h.db.Ping() == nil
	return SystemStatus{
		Ready:        dbOk,
		DBOk:         dbOk,
		APIUptimeSec: int64(time.Since(h.startedAt).Seconds()),
	}
}

func (h *DashboardHandler) alarms(ctx context.Context, sc dashScope, loc *time.Location) AlarmsBlock {
	out := AlarmsBlock{
		ActiveByLevel: map[string]int{"critical": 0, "high": 0, "medium": 0, "low": 0},
		Trend7d:       []TrendBucket{},
		RecentTop5:    []AlarmSummary{},
	}
	// Active counts.
	rows, err := h.db.Query(`
		SELECT LOWER(severity), COUNT(*) FROM alarm_events
		WHERE status IN ('ACTIVE','ACKNOWLEDGED') AND ` + sc.tags("tag_id") + ` GROUP BY LOWER(severity)`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var sev string
			var n int
			if err := rows.Scan(&sev, &n); err == nil {
				out.ActiveByLevel[sev] = n
				out.ActiveTotal += n
			}
		}
	}
	// Fired last 24h.
	_ = h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM alarm_events WHERE trigger_time > NOW() - INTERVAL '24 hours' AND `+sc.tags("tag_id")).
		Scan(&out.Last24hFired)

	// The last seven days, oldest first; one without alarms is a zero.
	days := lastDays(time.Now().In(loc), 7)
	from := make([]time.Time, len(days))
	for i, d := range days {
		from[i] = d.From
		out.Trend7d = append(out.Trend7d, TrendBucket{Bucket: d.From, Date: d.From.Format(time.DateOnly)})
	}
	//nolint:gosec // the scope is an int of the session (dashboard_scope.go); every value is an argument
	rows2, err := h.db.QueryContext(ctx, `
		SELECT width_bucket(trigger_time, $1::timestamptz[]) - 1 AS day, COUNT(*)
		FROM alarm_events
		WHERE trigger_time >= $2 AND trigger_time < $3 AND `+sc.tags("tag_id")+`
		GROUP BY day`, pq.Array(from), from[0], days[len(days)-1].To)
	if err == nil {
		defer rows2.Close()
		for rows2.Next() {
			var day, n int
			if rows2.Scan(&day, &n) == nil {
				out.Trend7d[day].Count = n
			}
		}
	}

	// Recent top 5 with tag + gateway names — joins are cheap on small tables.
	rows3, err := h.db.Query(`
		SELECT e.id, e.severity, e.status, COALESCE(e.message,''), e.trigger_time,
		       COALESCE(t.alias,''), COALESCE(g.name,'')
		FROM alarm_events e
		LEFT JOIN tags t ON t.id = e.tag_id
		LEFT JOIN gateways g ON g.id = t.gateway_id
		WHERE ` + sc.tags("e.tag_id") + `
		ORDER BY e.trigger_time DESC LIMIT 5`)
	if err == nil {
		defer rows3.Close()
		for rows3.Next() {
			var a AlarmSummary
			if err := rows3.Scan(&a.ID, &a.Severity, &a.Status, &a.Message, &a.TriggerTime, &a.TagAlias, &a.GatewayName); err == nil {
				out.RecentTop5 = append(out.RecentTop5, a)
			}
		}
	}
	return out
}

func (h *DashboardHandler) gateways(sc dashScope) GatewaysBlock {
	out := GatewaysBlock{OfflineList: []GatewayBrief{}}
	// The health is in Redis (gateway_health:<id>), as GET /api/gateways
	// reads it.
	rows, err := h.db.QueryContext(context.Background(),
		`SELECT id, name, driver_type FROM gateways WHERE enabled = true AND `+sc.gateways("id")+` ORDER BY name`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	var list []GatewayBrief
	var ids []int
	for rows.Next() {
		var g GatewayBrief
		if err := rows.Scan(&g.ID, &g.Name, &g.DriverType); err != nil {
			continue
		}
		list, ids = append(list, g), append(ids, g.ID)
	}
	if h.Redis == nil {
		out.Unknown = len(list)
		return out
	}
	reports := gatewayReports(h.Redis, ids...)
	for _, g := range list {
		switch reports[g.ID].health {
		case "online":
			out.Online++
		case "unknown":
			out.Unknown++ // Redis is away: nothing can be said of the gateway
		default:
			// No health at all reads as offline, as on the gateways page: a
			// driver that never reported is not running.
			out.Offline++
			out.OfflineList = append(out.OfflineList, g)
		}
	}
	return out
}

func (h *DashboardHandler) operations(sc dashScope) OperationsBlock {
	out := OperationsBlock{
		NotifMinSeverity: "medium",
	}
	// Settings notifiche.
	get := func(key string) string {
		var v string
		_ = h.db.QueryRow(`SELECT value FROM global_settings WHERE key = $1`, key).Scan(&v)
		return v
	}
	out.NotifEmailEnabled = strings.EqualFold(get("notif_email_enabled"), "true")
	out.NotifTelegramEnabled = strings.EqualFold(get("notif_telegram_enabled"), "true")
	if s := get("notif_min_severity"); s != "" {
		out.NotifMinSeverity = s
	}

	// Conteggio attività operatori ultime 24h — recipe_runs, audit_logs(tag.write), audit_logs(login).
	_ = h.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM recipe_runs WHERE triggered_at > NOW() - INTERVAL '24 hours' AND `+sc.orgCol("org_id")+` AND `+sc.recipes("recipe_id")).Scan(&out.RecipeLoads24h)
	_ = h.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'tag.write' AND created_at > NOW() - INTERVAL '24 hours' AND `+sc.users("user_id")).Scan(&out.Writes24h)
	_ = h.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE action = 'login' AND success = true AND created_at > NOW() - INTERVAL '24 hours' AND `+sc.users("user_id")).Scan(&out.Logins24h)
	return out
}

func (h *DashboardHandler) activity(sc dashScope) []ActivityEvent {
	// Timeline unificata: ultimi 5 di ogni tipo, fusi e riordinati per timestamp.
	events := []ActivityEvent{}

	// Alarms (recent).
	rows, err := h.db.Query(`
		SELECT trigger_time, severity, COALESCE(message,''), COALESCE((
			SELECT alias FROM tags WHERE id = tag_id), '')
		FROM alarm_events WHERE ` + sc.tags("tag_id") + ` ORDER BY trigger_time DESC LIMIT 5`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var t time.Time
			var sev, msg, alias string
			if err := rows.Scan(&t, &sev, &msg, &alias); err == nil {
				title := "Allarme " + alias
				if msg != "" {
					title = msg
				}
				events = append(events, ActivityEvent{
					Type: "alarm", Timestamp: t, Title: title,
					Details: alias, Severity: sev,
				})
			}
		}
	}

	// Recipe loads.
	rows2, err := h.db.Query(`
		SELECT triggered_at, COALESCE(triggered_username,''),
		       COALESCE((SELECT name FROM recipes WHERE id = recipe_id), '?'), status
		FROM recipe_runs WHERE ` + sc.orgCol("org_id") + ` AND ` + sc.recipes("recipe_id") + ` ORDER BY triggered_at DESC LIMIT 5`)
	if err == nil {
		defer rows2.Close()
		for rows2.Next() {
			var t time.Time
			var who, name, status string
			if err := rows2.Scan(&t, &who, &name, &status); err == nil {
				events = append(events, ActivityEvent{
					Type: "recipe", Timestamp: t,
					Title:   "Ricetta " + name,
					Details: who + ", " + status,
				})
			}
		}
	}

	// Tag writes (audit).
	rows3, err := h.db.Query(`
		SELECT created_at, COALESCE(username,''), COALESCE(details::text,'')
		FROM audit_logs WHERE action = 'tag.write' AND success = true AND ` + sc.users("user_id") + `
		ORDER BY created_at DESC LIMIT 5`)
	if err == nil {
		defer rows3.Close()
		for rows3.Next() {
			var t time.Time
			var who, details string
			if err := rows3.Scan(&t, &who, &details); err == nil {
				events = append(events, ActivityEvent{
					Type: "write", Timestamp: t,
					Title:   "Write PLC",
					Details: who,
				})
			}
		}
	}

	// Logins.
	rows4, err := h.db.Query(`
		SELECT created_at, COALESCE(username,''), COALESCE(ip_address,'')
		FROM audit_logs WHERE action = 'login' AND success = true AND ` + sc.users("user_id") + `
		ORDER BY created_at DESC LIMIT 5`)
	if err == nil {
		defer rows4.Close()
		for rows4.Next() {
			var t time.Time
			var who, ip string
			if err := rows4.Scan(&t, &who, &ip); err == nil {
				events = append(events, ActivityEvent{
					Type: "login", Timestamp: t,
					Title:   "Login " + who,
					Details: ip,
				})
			}
		}
	}

	// Ordina desc per timestamp e taglia a 12.
	sortByTimestampDesc(events)
	if len(events) > 12 {
		events = events[:12]
	}
	return events
}

// sortByTimestampDesc fa insertion sort — la lista è ≤20 elementi quindi
// non vale la pena importare "sort" solo per questa chiamata.
func sortByTimestampDesc(events []ActivityEvent) {
	for i := 1; i < len(events); i++ {
		for j := i; j > 0 && events[j-1].Timestamp.Before(events[j].Timestamp); j-- {
			events[j-1], events[j] = events[j], events[j-1]
		}
	}
}

func (h *DashboardHandler) kpis(ctx context.Context, sc dashScope) []KPIWidget {
	// Alarms a day, over the last 7 days and over the 7 before.
	alarms := func(from, to int) *float64 {
		n := h.count(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM alarm_events WHERE trigger_time > NOW() - INTERVAL '%d days'
			AND trigger_time <= NOW() - INTERVAL '%d days' AND `, from, to)+sc.tags("tag_id"))
		if n != nil {
			*n /= 7
		}
		return n
	}
	// What people did in the last 24 hours, and in the 24 before.
	done := func(table, at, where string) (now, before *float64) {
		q := `SELECT COUNT(*) FROM ` + table + ` WHERE ` + where + ` AND ` + at
		return h.count(ctx, q+` > NOW() - INTERVAL '24 hours'`),
			h.count(ctx, q+` > NOW() - INTERVAL '48 hours' AND `+at+` <= NOW() - INTERVAL '24 hours'`)
	}
	users := sc.users("user_id")
	writes, writesBefore := done("audit_logs", "created_at", "action = 'tag.write' AND success AND "+users)
	recipes, recipesBefore := done("recipe_runs", "triggered_at", sc.orgCol("org_id")+" AND "+sc.recipes("recipe_id"))
	logins, loginsBefore := done("audit_logs", "created_at", "action = 'login' AND success AND "+users)
	critical := h.count(ctx, `SELECT COUNT(*) FROM alarm_events
		WHERE status IN ('ACTIVE','ACKNOWLEDGED') AND LOWER(severity) = 'critical' AND `+sc.tags("tag_id"))
	return []KPIWidget{
		kpi("alarms_per_day", "Allarmi al giorno", alarms(7, 0), "/g", alarms(14, 7), "down"),
		kpi("open_critical", "Critical attivi", critical, "", nil, "down"),
		kpi("writes_24h", "Write PLC (24h)", writes, "", writesBefore, "up"),
		kpi("recipe_loads_24h", "Ricette caricate (24h)", recipes, "", recipesBefore, "up"), //nolint:misspell // Italian
		kpi("logins_24h", "Login (24h)", logins, "", loginsBefore, "flat"),
		kpi("bad_quality", "Tag in errore", h.tagsInError(ctx, sc), "", nil, "down"),
	}
}

// count runs a query that counts; nil when it fails, which is not zero.
func (h *DashboardHandler) count(ctx context.Context, query string) *float64 {
	var n float64
	if err := h.db.QueryRowContext(ctx, query).Scan(&n); err != nil {
		slog.Error("dashboard: a KPI", "error", err)
		return nil
	}
	return &n
}

// tagsInError counts the tags whose current value cannot be relied on: bad or
// uncertain, as the driver or the silence of the device made it. The current value is
// the live one or, for a tag that has none, the last one stored. A tag that
// has never had a value is not in error, nor is one of a gateway that is
// switched off.
func (h *DashboardHandler) tagsInError(asked context.Context, sc dashScope) *float64 {
	count := func() (int, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(asked), 30*time.Second)
		defer cancel()
		tags, err := h.enabledTags(ctx, sc)
		if err != nil {
			return 0, err
		}
		n := 0
		var live map[int]models.TagPayload
		if h.Redis != nil {
			if live, err = livevalue.Get(h.Redis, tags); err != nil {
				slog.Warn("dashboard: the live values", "error", err)
			}
		}
		var rest []int64
		for _, t := range tags {
			if v, ok := live[t]; !ok {
				rest = append(rest, int64(t))
			} else if v.Quality != models.QualityGood {
				n++
			}
		}
		last, err := lastReadings(ctx, h.db, rest)
		if err != nil {
			return 0, err
		}
		for _, r := range last {
			if r.Quality != history.Good {
				n++
			}
		}
		return n, nil
	}
	var n int
	var err error
	if sc.plant.Limited() { // not the organization's figure
		n, err = count()
	} else {
		n, err = h.inError.Get(sc.org, count)
	}
	if err != nil {
		slog.Error("dashboard: tags in error", "error", err)
		return nil
	}
	v := float64(n)
	return &v
}

func (h *DashboardHandler) enabledTags(ctx context.Context, sc dashScope) ([]int, error) {
	//nolint:gosec // the scope's conditions are of constants and integers
	rows, err := h.db.QueryContext(ctx, `SELECT t.id FROM tags t JOIN gateways g ON g.id = t.gateway_id
		WHERE g.enabled AND t.enabled AND `+sc.gateways("g.id"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// kpi is a figure with how it moved from the period before (nil: there is
// none to compare with).
func kpi(key, label string, current *float64, unit string, before *float64, goodWhen string) KPIWidget {
	return KPIWidget{
		Key: key, Label: label, Value: current, Unit: unit, GoodWhen: goodWhen,
		DeltaPct: deltaPct(current, before), Trend: trendOf(current, before),
	}
}

// trendOf is which way a figure went; flat within 2 %, which is noise.
func trendOf(current, before *float64) string {
	if current == nil || before == nil {
		return "flat"
	}
	switch noise := math.Abs(*before) * 0.02; {
	case *current > *before+noise:
		return "up"
	case *current < *before-noise:
		return "down"
	}
	return "flat"
}

// applyTargets reads the thresholds of the KPIs from the settings:
// kpi_target_<key>, the most acceptable, when down is good, and
// kpi_target_<key>_min, the least, when it is not.
func (h *DashboardHandler) applyTargets(kpis []KPIWidget) []KPIWidget {
	for i := range kpis {
		k := &kpis[i]
		key := "kpi_target_" + k.Key
		if k.GoodWhen != "down" {
			key += "_min"
		}
		var raw string
		_ = h.db.QueryRow(`SELECT value FROM global_settings WHERE key = $1`, key).Scan(&raw)
		target := parseFloat(strings.TrimSpace(raw))
		if target < 0 {
			continue
		}
		k.Target = &target
		k.judge()
	}
	return kpis
}

// parseFloat ritorna -1 quando il valore non è parsabile — convenzione
// interna che indica "nessun target valido" così applyTargets salta
// l'aggancio del target senza richiedere un secondo return value.
func parseFloat(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return -1
	}
	return f
}
