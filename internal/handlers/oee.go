// Package handlers — OEE (Overall Equipment Effectiveness).
//
// OEE = Availability × Performance × Quality (ISO 22400).
//
// Modello multi-profilo:
//   - 0 profili → modalità "legacy": un singolo calcolo OEE per
//     l'organizzazione, basato sui settings globali `oee_*`. Funziona
//     out-of-the-box anche senza tag configurati (fallback euristici).
//   - 1+ profili → ogni profilo è un'unità di misura indipendente (una
//     linea, una macchina, un reparto). La dashboard mostra una card
//     per profilo + un rollup di fabbrica (media aritmetica).
//
// Il calcolo è parametrizzato da un `oeeConfig`: 3 tag id + window +
// target. Stesso codice gira sia per i profili che per la modalità legacy.
//
// Fallback euristici (quando i tag id sono 0):
//   - Availability = 1 - (durata totale critical attivi / finestra)
//   - Performance  = % campioni con quality=0 nella finestra
//   - Quality      = idem (in attesa di tag good configurato)
//
// Modalità tag-driven (tag id > 0):
//   - Availability = % campioni di run_time_tag con valore > 0
//   - Performance  = pieces_produced / (target_pph × ore_finestra) × 100
//   - Quality      = pieces_good / pieces_produced × 100
package handlers

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/intervals"
	"github.com/ralph/industrial-edge-middleware/internal/memo"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
	"github.com/ralph/industrial-edge-middleware/internal/plantscope"
	"github.com/ralph/industrial-edge-middleware/internal/shifts"
)

// OEEHandler espone gli endpoint /api/oee*.
type OEEHandler struct {
	db *sql.DB
	// overviews keeps each organization's overview a few seconds: it reads
	// every line's window of history, and a plant's dashboards, kiosks and
	// panels all poll it.
	overviews memo.Cache[int, OEEOverview]
}

// overviewTTL is how long an overview is answered again: the window it
// covers is hours long, the screens refresh every 30 s. For five times as
// long after that it is still answered while a new one is computed, so a
// screen never waits for it.
// OPENEDGE_OEE_OVERVIEW_TTL changes it (0: computed at every request).
func overviewTTL() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("OPENEDGE_OEE_OVERVIEW_TTL")); err == nil && d >= 0 {
		return d
	}
	return 10 * time.Second
}

func NewOEEHandler(db *sql.DB) *OEEHandler {
	return &OEEHandler{db: db, overviews: memo.Cache[int, OEEOverview]{TTL: overviewTTL(), Stale: 5 * overviewTTL()}}
}

// oeeConfig è il "ricettario" di un calcolo OEE: cosa misuriamo, su
// quale tag, su quale finestra, contro quale target. Usato sia per i
// profili (letto dal DB) che per la modalità legacy (letto dai settings).
type oeeConfig struct {
	WindowMin          int
	Target             float64 // target OEE % (0 = nessun target)
	RunTimeTagID       int     // 0 = fallback
	ProducedTagID      int     // 0 = fallback
	GoodTagID          int     // 0 = fallback
	TargetPPH          float64 // pezzi/ora atteso
	RespectShifts      bool    // true → Availability divide per PPT, no per wall clock
	RespectMaintenance bool    // true → finestre manutenzione sottratte da PPT
	// OrgID is the profile's organization: whose shifts plan its production
	// time. 0 for the legacy single-snapshot mode, which reads every shift.
	OrgID int
	// The profile's line, when it names one: the critical alarms that count
	// as its downtime when no run-time tag is configured. 0 = not set.
	AreaID    int
	GatewayID int
	// AvailabilityMode selects the downtime source: "values" (default,
	// learned per-tag bands) or "alarms" (open time of critical alarms).
	AvailabilityMode string
}

// sourceNone marks a factor that is not measured: no tag is configured for
// it. Its value is 100, a neutral factor, so the OEE is the product of what
// is measured; the UI shows it as not measured rather than as a number.
const sourceNone = "none"

// OEESnapshot è un calcolo OEE singolo (per un profilo o per la modalità
// legacy). La UI ne mostra il numero grande + breakdown A/P/Q.
type OEESnapshot struct {
	OEE          float64 `json:"oee"`
	Availability float64 `json:"availability"`
	Performance  float64 `json:"performance"`
	Quality      float64 `json:"quality"`

	AvailabilitySource string `json:"availability_source"`
	PerformanceSource  string `json:"performance_source"`
	QualitySource      string `json:"quality_source"`

	WindowMinutes int      `json:"window_minutes"`
	Target        *float64 `json:"target,omitempty"`
	// PlannedMinutes is the planned production time in the window: the
	// window itself, or what the shifts and maintenance leave of it when the
	// profile respects them. Unplanned: none — a day with no shift. Such a
	// window is not part of the OEE: it is left out of every average.
	PlannedMinutes float64 `json:"planned_minutes"`
	Unplanned      bool    `json:"unplanned,omitempty"`

	CriticalDowntimeMin float64 `json:"critical_downtime_min"`
	PiecesProduced      float64 `json:"pieces_produced,omitempty"`
	PiecesGood          float64 `json:"pieces_good,omitempty"`
	TargetPiecesPerHour float64 `json:"target_pieces_per_hour,omitempty"`
}

// OEEProfileSnapshot è uno snapshot OEE etichettato — i campi extra
// (profile_id, name, area_name) servono alla dashboard per renderizzare
// la griglia di card "OEE per profilo".
type OEEProfileSnapshot struct {
	ProfileID   int         `json:"profile_id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	AreaID      *int        `json:"area_id,omitempty"`
	AreaName    string      `json:"area_name,omitempty"`
	Enabled     bool        `json:"enabled"`
	Snapshot    OEESnapshot `json:"snapshot"`
}

// OEEOverview è la response top-level dell'endpoint /api/oee.
// Due modalità:
//   - mode="legacy": un singolo snapshot OEE per l'organizzazione (Legacy).
//   - mode="profiles": lista di profili + rollup (media aritmetica).
type OEEOverview struct {
	Mode     string               `json:"mode"`
	Profiles []OEEProfileSnapshot `json:"profiles,omitempty"`
	Rollup   *OEESnapshot         `json:"rollup,omitempty"`
	Legacy   *OEESnapshot         `json:"legacy,omitempty"`
}

// Snapshot GET /api/oee — restituisce l'overview corrente.
func (h *OEEHandler) Snapshot(c *gin.Context) {
	org := oeeOrg(c)
	if plant := plantscope.From(c); plant.Limited() {
		c.JSON(http.StatusOK, h.overviewFor(c.Request.Context(), org, plant))
		return
	}
	key := -1
	if org != nil {
		key = *org
	}
	// Computed once for everyone asking at the same moment, and not with
	// the context of the first one (who may leave).
	ov, _ := h.overviews.Get(key, func() (OEEOverview, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return h.overviewFor(ctx, org, nil), nil
	})
	c.JSON(http.StatusOK, ov)
}

// overview è il punto di ingresso che decide tra modalità profiles e
// modalità legacy.
func (h *OEEHandler) overviewFor(ctx context.Context, org *int, plant *plantscope.Scope) OEEOverview {
	profiles := h.loadEnabledProfilesFor(org, plant)
	if len(profiles) == 0 {
		// Modalità legacy: una sola snapshot dai settings globali — only for
		// whoever those settings belong to (legacyAppliesTo).
		if plant.Limited() || !h.legacyAppliesTo(org) {
			return OEEOverview{Mode: "legacy"}
		}
		cfg := h.legacyConfig()
		snap := h.computeSnapshotAt(ctx, time.Now().UTC(), &cfg)
		return OEEOverview{Mode: "legacy", Legacy: &snap}
	}

	out := OEEOverview{Mode: "profiles"}
	now := time.Now().UTC()
	rollupSum := struct{ a, p, q, oee float64 }{}
	count := 0
	for _, p := range profiles {
		pcfg := p.config()
		snap := h.computeSnapshotAt(ctx, now, &pcfg)
		out.Profiles = append(out.Profiles, OEEProfileSnapshot{
			ProfileID:   p.ID,
			Name:        p.Name,
			Description: p.Description,
			AreaID:      p.AreaID,
			AreaName:    p.AreaName,
			Enabled:     p.Enabled,
			Snapshot:    snap,
		})
		if snap.Unplanned {
			continue
		}
		rollupSum.a += snap.Availability
		rollupSum.p += snap.Performance
		rollupSum.q += snap.Quality
		rollupSum.oee += snap.OEE
		count++
	}
	if count == 0 {
		// Every line off shift: nothing planned, no OEE to average.
		out.Rollup = &OEESnapshot{
			AvailabilitySource: "rollup", PerformanceSource: "rollup", QualitySource: "rollup",
			WindowMinutes: profiles[0].WindowMinutes, Unplanned: true,
		}
	}
	if count > 0 {
		// Rollup = media aritmetica delle 4 metriche tra tutti i profili
		// abilitati. Semplice, prevedibile; volutamente non "weighted by
		// pieces" per non rompersi quando alcuni profili sono in fallback
		// (pieces=0). Quando serve la media pesata, l'admin tipicamente la
		// vede già nel singolo profilo "Fabbrica" se decide di crearlo.
		fn := func(s float64) float64 { return s / float64(count) }
		out.Rollup = &OEESnapshot{
			OEE:                fn(rollupSum.oee),
			Availability:       fn(rollupSum.a),
			Performance:        fn(rollupSum.p),
			Quality:            fn(rollupSum.q),
			AvailabilitySource: "rollup",
			PerformanceSource:  "rollup",
			QualitySource:      "rollup",
			WindowMinutes:      profiles[0].WindowMinutes, // info, non sempre uniforme tra profili
		}
		if t := h.floatSetting("oee_target"); t > 0 {
			out.Rollup.Target = &t
		}
	}
	return out
}

// TagTestResult è il "lo provi prima di salvare" della config OEE:
// dato un tag id + un ruolo ("running" o "counter"), il backend legge
// gli ultimi N campioni e dice all'admin "sì, questo tag funziona per
// quel ruolo" o "no, ecco perché".
type TagTestResult struct {
	TagID        int      `json:"tag_id"`
	Alias        string   `json:"alias"`
	Code         string   `json:"code"`
	DataType     string   `json:"data_type"`
	SamplesCount int      `json:"samples_count"`
	CurrentValue float64  `json:"current_value"`
	FirstValue   float64  `json:"first_value"`
	LastValue    float64  `json:"last_value"`
	MinValue     float64  `json:"min_value"`
	MaxValue     float64  `json:"max_value"`
	Delta        float64  `json:"delta"`
	IsMonotonic  bool     `json:"is_monotonic"`
	IsBoolish    bool     `json:"is_boolish"`
	Warnings     []string `json:"warnings"`
	Ok           bool     `json:"ok"`
}

// TestTag GET /api/oee/test-tag/:id?role=running|counter — verdetto
// "questo tag funziona per il ruolo?" per il wizard config.
func (h *OEEHandler) TestTag(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid tag id"})
		return
	}
	role := c.Query("role")
	if role != "running" && role != "counter" {
		role = "counter"
	}

	out := TagTestResult{TagID: id, Warnings: []string{}}

	// Il tag deve appartenere all'org del chiamante (nil = global admin,
	// nessun vincolo): senza il join tags→gateways→areas→sites qualunque
	// utente autenticato leggerebbe alias, indirizzo PLC e valori di
	// produzione dei tag di un altro tenant iterando gli id.
	orgFilter := middleware.GetOrgFilterForQuery(c)

	var alias sql.NullString
	if err := h.db.QueryRow(`
		SELECT COALESCE(t.alias,''), t.code, t.data_type
		FROM tags t
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE t.id = $1 AND ($2::int IS NULL OR s.org_id = $2)`,
		id, orgFilter,
	).Scan(&alias, &out.Code, &out.DataType); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "tag not found"})
		return
	}
	out.Alias = alias.String

	rows, err := h.db.Query(`
		SELECT value FROM tag_history WHERE tag_id = $1
		ORDER BY time DESC LIMIT 50`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tag_history query failed"})
		return
	}
	defer rows.Close()

	var vals []float64
	for rows.Next() {
		var v float64
		if rows.Scan(&v) == nil {
			vals = append(vals, v)
		}
	}
	out.SamplesCount = len(vals)
	if len(vals) == 0 {
		out.Warnings = append(out.Warnings, "Nessun campione nelle ultime ore — il tag riceve dati?")
		out.Ok = false
		c.JSON(http.StatusOK, out)
		return
	}

	for i, j := 0, len(vals)-1; i < j; i, j = i+1, j-1 {
		vals[i], vals[j] = vals[j], vals[i]
	}
	out.FirstValue = vals[0]
	out.LastValue = vals[len(vals)-1]
	out.CurrentValue = out.LastValue
	out.Delta = out.LastValue - out.FirstValue
	out.MinValue = vals[0]
	out.MaxValue = vals[0]
	monotonic := true
	zeros, nonzeros := 0, 0
	for i, v := range vals {
		if v < out.MinValue {
			out.MinValue = v
		}
		if v > out.MaxValue {
			out.MaxValue = v
		}
		if i > 0 && v < vals[i-1] {
			monotonic = false
		}
		if v == 0 {
			zeros++
		} else {
			nonzeros++
		}
	}
	out.IsMonotonic = monotonic
	out.IsBoolish = zeros > 0 && nonzeros > 0 && out.MinValue >= 0 && out.MaxValue <= 1.0001

	switch role {
	case "running":
		out.Ok = out.IsBoolish
		if !out.IsBoolish {
			if out.MinValue == out.MaxValue {
				out.Warnings = append(out.Warnings,
					"Valore costante: il tag non cambia stato. Macchina ferma o tag sbagliato.")
			} else if out.MaxValue > 1 {
				out.Warnings = append(out.Warnings,
					"Valori > 1: sembra un analogico, non un BOOL on/off. Per running serve 0/1.")
			}
		}
	case "counter":
		out.Ok = monotonic && out.Delta > 0
		if !monotonic {
			out.Warnings = append(out.Warnings,
				"Il valore decresce in alcuni punti: counter resettato a fine turno? Usa un counter monotono.")
		}
		if out.Delta == 0 && monotonic {
			out.Warnings = append(out.Warnings,
				"Counter fermo nei campioni esaminati: linea non sta producendo o tag sbagliato.")
		}
	}
	c.JSON(http.StatusOK, out)
}

// OEEHistoryPoint è un campione del trend OEE — usato dalla mini-sparkline
// in dashboard "ultime 7g OEE".
type OEEHistoryPoint struct {
	Bucket time.Time `json:"bucket"`
	OEE    float64   `json:"oee"`
	// Unplanned: no shift that day, so no OEE (oee is 0 and means nothing).
	Unplanned bool `json:"unplanned,omitempty"`
}

// History GET /api/oee/history — trend OEE ultimi 7 giorni. In modalità
// profili usa il rollup; in modalità legacy usa il singolo calcolo.
func (h *OEEHandler) History(c *gin.Context) {
	org := oeeOrg(c)
	plant := plantscope.From(c)
	profiles := h.loadEnabledProfilesFor(org, plant)
	legacy := len(profiles) == 0 && !plant.Limited() && h.legacyAppliesTo(org)
	out := []OEEHistoryPoint{}
	now := time.Now().UTC()
	for i := 6; i >= 0; i-- {
		d := time.Date(now.Year(), now.Month(), now.Day()-i, 0, 0, 0, 0, time.UTC)
		end := d.Add(24 * time.Hour)
		if i == 0 {
			end = now
		}
		var oeeVal float64
		if len(profiles) == 0 {
			if !legacy {
				out = append(out, OEEHistoryPoint{Bucket: d})
				continue
			}
			cfg := h.legacyConfig()
			cfg.WindowMin = 24 * 60
			snap := h.computeSnapshotAt(c.Request.Context(), end, &cfg)
			out = append(out, OEEHistoryPoint{Bucket: d, OEE: snap.OEE, Unplanned: snap.Unplanned})
			continue
		}
		sum, planned := 0.0, 0
		for i := range profiles {
			cfg := profiles[i].config()
			cfg.WindowMin = 24 * 60
			snap := h.computeSnapshotAt(c.Request.Context(), end, &cfg)
			if snap.Unplanned {
				continue
			}
			sum += snap.OEE
			planned++
		}
		if planned == 0 {
			out = append(out, OEEHistoryPoint{Bucket: d, Unplanned: true})
			continue
		}
		oeeVal = sum / float64(planned)
		out = append(out, OEEHistoryPoint{Bucket: d, OEE: oeeVal})
	}
	c.JSON(http.StatusOK, out)
}

// ProfileHistory GET /api/oee/profiles/:id/history — trend OEE 7g per
// un singolo profilo.
func (h *OEEHandler) ProfileHistory(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	// Scoping org: un profilo di un altro tenant non deve essere leggibile
	// (il trend espone la produzione della sua linea).
	p, err := h.loadProfile(id, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "profile not found"})
		return
	}
	out := []OEEHistoryPoint{}
	now := time.Now().UTC()
	for i := 6; i >= 0; i-- {
		d := time.Date(now.Year(), now.Month(), now.Day()-i, 0, 0, 0, 0, time.UTC)
		end := d.Add(24 * time.Hour)
		if i == 0 {
			end = now
		}
		cfg := p.config()
		cfg.WindowMin = 24 * 60
		snap := h.computeSnapshotAt(c.Request.Context(), end, &cfg)
		if snap.Unplanned {
			out = append(out, OEEHistoryPoint{Bucket: d, Unplanned: true})
			continue
		}
		out = append(out, OEEHistoryPoint{Bucket: d, OEE: snap.OEE})
	}
	c.JSON(http.StatusOK, out)
}

// computeSnapshotAt è il calcolo del singolo OEE: chiamato da snapshot,
// rollup, history, ovunque. Tutto pesca da `cfg` — niente più letture
// scattered di global_settings.
func (h *OEEHandler) computeSnapshotAt(ctx context.Context, end time.Time, cfg *oeeConfig) OEESnapshot {
	out := OEESnapshot{WindowMinutes: cfg.WindowMin}
	start := end.Add(-time.Duration(cfg.WindowMin) * time.Minute)
	out.PlannedMinutes = float64(cfg.WindowMin)
	if cfg.RespectShifts || cfg.RespectMaintenance {
		out.PlannedMinutes = finiteOr(h.computePPT(start, end, *cfg), 0)
	}
	out.Unplanned = out.PlannedMinutes <= 0

	out.Availability, out.AvailabilitySource, out.CriticalDowntimeMin =
		h.computeAvailability(ctx, start, end, cfg)
	out.Performance, out.PerformanceSource, out.PiecesProduced, out.TargetPiecesPerHour =
		h.computePerformance(start, end, *cfg)
	out.Quality, out.QualitySource, out.PiecesGood =
		h.computeQuality(start, end, out.PiecesProduced, *cfg)

	a := clamp01(out.Availability / 100)
	p := clamp01(out.Performance / 100)
	q := clamp01(out.Quality / 100)
	out.OEE = a * p * q * 100

	// NaN must never leave this function: encoding/json drops the whole
	// body after the 200 header and the UI crashes on .map.
	out.Availability = finiteOr(out.Availability, 0)
	out.Performance = finiteOr(out.Performance, 100)
	out.Quality = finiteOr(out.Quality, 100)
	out.OEE = finiteOr(out.OEE, 0)
	out.CriticalDowntimeMin = finiteOr(out.CriticalDowntimeMin, 0)
	out.PiecesProduced = finiteOr(out.PiecesProduced, 0)
	out.PiecesGood = finiteOr(out.PiecesGood, 0)

	if cfg.Target > 0 {
		t := cfg.Target
		out.Target = &t
	}
	return out
}

// computeAvailability — tag-driven se cfg.RunTimeTagID > 0, altrimenti
// fallback su downtime allarmi critical.
//
// Quando cfg.RespectShifts=true, il denominatore non è più la wall clock
// window ma il Planned Production Time (vedi computePPT): si esclude il
// tempo fuori turno e le finestre di manutenzione. Una linea che non
// lavora di domenica non viene così penalizzata.
// computeAvailabilityFromAlarms — the pre-values downtime source, kept for
// profiles that explicitly choose availability_mode='alarms': open time of
// the profile's critical alarms over the window (overlaps capped, weekends
// fall back to wall clock instead of forcing 100%).
func (h *OEEHandler) computeAvailabilityFromAlarms(ctx context.Context, start, end time.Time, cfg *oeeConfig) (float64, string, float64) {
	var downSec float64
	_ = h.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(
			EXTRACT(EPOCH FROM (
				LEAST(COALESCE(ae.clear_time, NOW()), $2) -
				GREATEST(ae.trigger_time, $1)
			))
		), 0)::float8
		FROM alarm_events ae
		JOIN tags t ON t.id = ae.tag_id
		JOIN gateways g ON g.id = t.gateway_id
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		WHERE LOWER(ae.severity) = 'critical'
		  AND ae.trigger_time < $2
		  AND COALESCE(ae.clear_time, NOW()) > $1
		  AND ($3 = 0 OR s.org_id = $3)
		  AND ($4 = 0 OR a.id = $4)
		  AND ($5 = 0 OR g.id = $5)`,
		start, end, cfg.OrgID, cfg.AreaID, cfg.GatewayID,
	).Scan(&downSec)
	if downSec < 0 {
		downSec = 0
	}
	downMin := downSec / 60
	pptMin := float64(cfg.WindowMin)
	if cfg.RespectShifts || cfg.RespectMaintenance {
		pptMin = h.computePPT(start, end, *cfg)
	}
	if pptMin <= 0 {
		// Nothing planned (no shift, all maintenance): no downtime either.
		// The window is marked unplanned and left out of the OEE.
		return 100, "alarms", 0
	}
	if downMin > pptMin {
		downMin = pptMin
	}
	availability := (1 - downMin/pptMin) * 100
	if availability < 0 {
		availability = 0
	}
	if availability > 100 {
		availability = 100
	}
	return availability, "alarms", downMin
}

func (h *OEEHandler) computeAvailability(ctx context.Context, start, end time.Time, cfg *oeeConfig) (float64, string, float64) {
	if cfg.RunTimeTagID > 0 {
		// By time, not by rows: a value is stored when it changes, and an
		// outage of eight hours is one row with no value. Each row counts
		// until the next. With no row in the window only an outage that began
		// before it says anything.
		var total, running sql.NullFloat64
		_ = h.db.QueryRowContext(ctx, `
			WITH r AS (
				(SELECT time, value, value IS NULL AS says FROM tag_history
				 WHERE tag_id = $1 AND time <= $2 ORDER BY time DESC LIMIT 1)
				UNION ALL
				SELECT time, value, true FROM tag_history WHERE tag_id = $1 AND time > $2 AND time <= $3
			), held AS (
				SELECT value, says, EXTRACT(EPOCH FROM
					LEAD(time, 1, $3::timestamptz) OVER (ORDER BY time) - GREATEST(time, $2::timestamptz)) AS sec
				FROM r
			)
			SELECT SUM(sec), COALESCE(SUM(sec) FILTER (WHERE value > 0), 0) FROM held HAVING bool_or(says)`,
			cfg.RunTimeTagID, start, end,
		).Scan(&total, &running)
		if total.Float64 > 0 {
			return running.Float64 / total.Float64 * 100, "tag", 0
		}
	}

	if cfg.AvailabilityMode == "alarms" {
		return h.computeAvailabilityFromAlarms(ctx, start, end, cfg)
	}

	// Value-driven (default): the share of the window each tag spent inside
	// its learned band (tag_bands, learned again every day from 30 days
	// of alarm-free history). A reading out of band means that point was not
	// producing — pressure collapsed, flow gone — regardless of whether any
	// alarm rule fired.
	tags, err := h.bandTagWindows(ctx, start, end, cfg)
	if err != nil {
		log.Printf("[OEE] availability values: %v", err)
	}
	return valuesAvailability(tags, start, end)
}

// bandTagWindow is what one banded tag did in an availability window.
type bandTagWindow struct {
	// Seconds its readings account for, each until the next one, and those of
	// them inside the band; an outage's row has no value and is not inside.
	// Zero with no reading in the window.
	Covered, InBand float64
	// Its last reading before the window, within a week, and, only for a tag
	// with none in it, the median gap between its readings over that week.
	LastBefore *time.Time
	LastInBand bool
	MedianGap  time.Duration
}

// silenceGrace is how long a tag may go without reporting before its
// silence counts as downtime: twice its usual gap. A datalogger that sends
// every 30 minutes, or every 8 hours, is not down in the hours in between.
func silenceGrace(medianGap time.Duration) time.Duration { return 2 * medianGap }

// valuesAvailability turns the per-tag windows into an availability.
//
// A tag silent in the window whose last reading is within its grace still
// holds that reading's state, in band or not. A tag silent for longer than that
// counts as stopped, for as long as the tags that did report account for:
// silence is downtime, never absence of evidence.
func valuesAvailability(tags []bandTagWindow, start, end time.Time) (float64, string, float64) {
	window := end.Sub(start).Seconds()
	var total, inBand, reporting, silent float64
	for i := range tags {
		t := &tags[i]
		switch {
		case t.Covered > 0:
			total += t.Covered
			inBand += t.InBand
			reporting++
		case t.LastBefore != nil && t.MedianGap > 0 && end.Sub(*t.LastBefore) <= silenceGrace(t.MedianGap):
			total += window
			reporting++
			if t.LastInBand {
				inBand += window
			}
		default:
			silent++
		}
	}
	if total == 0 {
		if silent > 0 {
			// Every banded tag silent: the line is down for the whole
			// window. (Must return before the division below: 0/0 is NaN,
			// it poisons oee_history and kills the history page JSON.)
			return 0, "values", end.Sub(start).Minutes()
		}
		// Nothing reported in this window: no evidence either way.
		return 100, "no-data", 0
	}
	total += silent * total / reporting
	availability := inBand / total * 100
	downMin := (total - inBand) / total * end.Sub(start).Minutes()
	return availability, "values", downMin
}

// bandTagWindows reads, for every banded tag in the profile's scope, what its
// readings in (start, end] and the last before them account for; for one with
// none, that last reading and its usual reporting gap.
func (h *OEEHandler) bandTagWindows(ctx context.Context, start, end time.Time, cfg *oeeConfig) ([]bandTagWindow, error) {
	rows, err := h.db.QueryContext(ctx, `
		WITH scoped AS (
			SELECT t.id, b.band_low, b.band_high
			FROM tags t
			JOIN tag_bands b ON b.tag_id = t.id
			JOIN gateways g ON g.id = t.gateway_id
			JOIN areas a ON a.id = g.area_id
			JOIN sites s ON s.id = a.site_id
			WHERE ($3 = 0 OR s.org_id = $3)
			  AND ($4 = 0 OR a.id = $4)
			  AND ($5 = 0 OR g.id = $5)
		), r AS (
			SELECT sc.id, h.time, h.value BETWEEN sc.band_low AND sc.band_high AS inband, true AS here
			FROM tag_history h
			JOIN scoped sc ON sc.id = h.tag_id
			WHERE h.time > $1 AND h.time <= $2
			UNION ALL
			SELECT sc.id, last.time, last.inband, false
			FROM scoped sc
			CROSS JOIN LATERAL (
				SELECT h.time, h.value BETWEEN sc.band_low AND sc.band_high AS inband
				FROM tag_history h
				WHERE h.tag_id = sc.id AND h.time > $1::timestamptz - INTERVAL '7 days' AND h.time <= $1
				ORDER BY h.time DESC LIMIT 1
			) last
		), held AS (
			SELECT *, EXTRACT(EPOCH FROM LEAD(time, 1, $2::timestamptz) OVER (PARTITION BY id ORDER BY time)
				- GREATEST(time, $1::timestamptz)) AS sec
			FROM r
		), win AS (
			SELECT id, bool_or(here) AS seen, SUM(sec) AS covered, SUM(sec) FILTER (WHERE inband) AS inb,
				MIN(time) FILTER (WHERE NOT here) AS last_time, bool_or(inband) FILTER (WHERE NOT here) AS last_inband
			FROM held GROUP BY id
		)
		SELECT CASE WHEN w.seen THEN w.covered ELSE 0 END, CASE WHEN w.seen THEN COALESCE(w.inb, 0) ELSE 0 END,
			w.last_time, COALESCE(w.last_inband, false), COALESCE(gap.median_sec, 0)
		FROM scoped sc
		LEFT JOIN win w ON w.id = sc.id
		LEFT JOIN LATERAL (
			SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY d) AS median_sec
			FROM (
				SELECT EXTRACT(EPOCH FROM h.time - lag(h.time) OVER (ORDER BY h.time)) AS d
				FROM tag_history h
				WHERE w.seen IS NOT TRUE AND h.tag_id = sc.id
				  AND h.time > $1 - INTERVAL '7 days' AND h.time <= $1
			) gaps
			WHERE d > 0
		) gap ON true`,
		start, end, cfg.OrgID, cfg.AreaID, cfg.GatewayID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []bandTagWindow
	for rows.Next() {
		var t bandTagWindow
		var last sql.NullTime
		var median float64
		if err := rows.Scan(&t.Covered, &t.InBand, &last, &t.LastInBand, &median); err != nil {
			return nil, err
		}
		if last.Valid {
			lt := last.Time
			t.LastBefore = &lt
		}
		t.MedianGap = time.Duration(median * float64(time.Second))
		out = append(out, t)
	}
	return out, rows.Err()
}

// computePerformance — tag-driven se cfg.ProducedTagID > 0 && cfg.TargetPPH > 0.
func (h *OEEHandler) computePerformance(start, end time.Time, cfg oeeConfig) (float64, string, float64, float64) {
	if cfg.ProducedTagID > 0 && cfg.TargetPPH > 0 {
		var firstV, lastV sql.NullFloat64
		_ = h.db.QueryRow(`
			SELECT value FROM tag_history
			WHERE tag_id = $1 AND time > $2 AND time <= $3
			ORDER BY time ASC LIMIT 1`,
			cfg.ProducedTagID, start, end,
		).Scan(&firstV)
		_ = h.db.QueryRow(`
			SELECT value FROM tag_history
			WHERE tag_id = $1 AND time > $2 AND time <= $3
			ORDER BY time DESC LIMIT 1`,
			cfg.ProducedTagID, start, end,
		).Scan(&lastV)
		if firstV.Valid && lastV.Valid && lastV.Float64 >= firstV.Float64 {
			pieces := lastV.Float64 - firstV.Float64
			expected := cfg.TargetPPH * (float64(cfg.WindowMin) / 60)
			if expected > 0 {
				p := pieces / expected * 100
				if p > 100 {
					p = 100
				}
				return p, "tag", pieces, cfg.TargetPPH
			}
		}
	}

	// No pieces counter: performance is not measured. The "fallback" here
	// counted tag_history rows by a quality column the table does not have;
	// the query failed, the error was dropped, and every line showed 100%
	// performance as if it had been measured — counted, had it worked, over
	// every organization's samples.
	return 100, sourceNone, 0, cfg.TargetPPH
}

// computeQuality — tag-driven se cfg.GoodTagID > 0 && produced > 0.
func (h *OEEHandler) computeQuality(start, end time.Time, produced float64, cfg oeeConfig) (float64, string, float64) {
	if cfg.GoodTagID > 0 && produced > 0 {
		var firstV, lastV sql.NullFloat64
		_ = h.db.QueryRow(`
			SELECT value FROM tag_history WHERE tag_id = $1 AND time > $2 AND time <= $3
			ORDER BY time ASC LIMIT 1`, cfg.GoodTagID, start, end).Scan(&firstV)
		_ = h.db.QueryRow(`
			SELECT value FROM tag_history WHERE tag_id = $1 AND time > $2 AND time <= $3
			ORDER BY time DESC LIMIT 1`, cfg.GoodTagID, start, end).Scan(&lastV)
		if firstV.Valid && lastV.Valid && lastV.Float64 >= firstV.Float64 {
			good := lastV.Float64 - firstV.Float64
			q := good / produced * 100
			if q > 100 {
				q = 100
			}
			return q, "tag", good
		}
	}

	// No good-pieces counter: quality is not measured (see computePerformance).
	return 100, sourceNone, 0
}

// ── Profili ─────────────────────────────────────────────────────────────

// OEEProfile è la row del DB. La uso sia per CRUD che per il calcolo
// (via config()).
//
// Nota sul scoping: i 3 tag OEE (run_time/produced/good) possono essere
// su gateway DIVERSI nella stessa org. Per la matematica A/P/Q il calcolo
// legge tag_history[tag_id], niente vincolo gateway. Per gli allarmi
// (loss tree), lo "scope" del profilo viene calcolato dinamicamente
// come l'unione dei gateway dei suoi 3 tag — vedi oee_losses.go.
// Il campo GatewayID resta nello schema per back-compat ma non è più
// usato dal worker loss tree.
type OEEProfile struct {
	ID                  int     `json:"id"`
	OrgID               int     `json:"org_id"`
	Name                string  `json:"name"`
	Description         string  `json:"description,omitempty"`
	AreaID              *int    `json:"area_id,omitempty"`
	AreaName            string  `json:"area_name,omitempty"`
	GatewayID           *int    `json:"gateway_id,omitempty"`
	RunTimeTagID        *int    `json:"run_time_tag_id,omitempty"`
	ProducedTagID       *int    `json:"produced_tag_id,omitempty"`
	GoodTagID           *int    `json:"good_tag_id,omitempty"`
	TargetPiecesPerHour float64 `json:"target_pieces_per_hour"`
	WindowMinutes       int     `json:"window_minutes"`
	TargetOEE           float64 `json:"target_oee"`
	DisplayOrder        int     `json:"display_order"`
	Enabled             bool    `json:"enabled"`
	RespectShifts       bool    `json:"respect_shifts"`
	RespectMaintenance  bool    `json:"respect_maintenance"`
	AvailabilityMode    string  `json:"availability_mode"`
}

func (p OEEProfile) config() oeeConfig {
	cfg := oeeConfig{
		WindowMin:          p.WindowMinutes,
		Target:             p.TargetOEE,
		TargetPPH:          p.TargetPiecesPerHour,
		RespectShifts:      p.RespectShifts,
		RespectMaintenance: p.RespectMaintenance,
		OrgID:              p.OrgID,
	}
	if p.AreaID != nil {
		cfg.AreaID = *p.AreaID
	}
	if p.GatewayID != nil {
		cfg.GatewayID = *p.GatewayID
	}
	if p.RunTimeTagID != nil {
		cfg.RunTimeTagID = *p.RunTimeTagID
	}
	if p.ProducedTagID != nil {
		cfg.ProducedTagID = *p.ProducedTagID
	}
	if p.GoodTagID != nil {
		cfg.GoodTagID = *p.GoodTagID
	}
	cfg.AvailabilityMode = p.AvailabilityMode
	return cfg
}

// loadEnabledProfiles ritorna tutti i profili attivi dell'organizzazione
// corrente (multi-tenant via OrganizationContext middleware). Nessuna org
// = profilo vuoto, vai in legacy mode.
func (h *OEEHandler) loadEnabledProfiles() []OEEProfile {
	return h.loadEnabledProfilesFor(nil, nil)
}

// oeeOrg is the organization filter for an OEE request: the caller's, or nil
// (every organization) for the global admin with none selected.
func oeeOrg(c *gin.Context) *int {
	if org, ok := middleware.GetOrganizationID(c); ok {
		return &org
	}
	if middleware.IsGlobalAdmin(c) {
		return nil
	}
	none := -1
	return &none
}

// loadEnabledProfilesFor reads the enabled profiles of org, or of every
// organization when org is nil (the hourly snapshot job); of those, the ones
// inside plant for an account limited to some sites or areas.
//
// The comment above said "of the current organization" and the query had no
// organization in it: the OEE overview, hierarchy and profile export, and the
// dashboard's OEE card, showed every organization's lines to everybody.
func (h *OEEHandler) loadEnabledProfilesFor(org *int, plant *plantscope.Scope) []OEEProfile {
	rows, err := h.db.Query(`
		SELECT p.id, p.org_id, p.name, COALESCE(p.description,''),
			p.area_id, COALESCE(a.name,''),
			p.gateway_id, p.run_time_tag_id, p.produced_tag_id, p.good_tag_id,
			p.target_pieces_per_hour, p.window_minutes, p.target_oee,
			p.display_order, p.enabled,
			COALESCE(p.respect_shifts, true), COALESCE(p.respect_maintenance, true),
			COALESCE(p.availability_mode, 'values')
		FROM oee_profiles p
		LEFT JOIN areas a ON a.id = p.area_id
		WHERE p.enabled = true AND ($1::int IS NULL OR p.org_id = $1)
		  AND `+plant.Row("p.area_id", "p.gateway_id", "p.run_time_tag_id", "p.produced_tag_id", "p.good_tag_id")+`
		ORDER BY p.display_order, p.name`, org)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []OEEProfile
	for rows.Next() {
		var p OEEProfile
		if err := rows.Scan(
			&p.ID, &p.OrgID, &p.Name, &p.Description,
			&p.AreaID, &p.AreaName,
			&p.GatewayID, &p.RunTimeTagID, &p.ProducedTagID, &p.GoodTagID,
			&p.TargetPiecesPerHour, &p.WindowMinutes, &p.TargetOEE,
			&p.DisplayOrder, &p.Enabled,
			&p.RespectShifts, &p.RespectMaintenance,
			&p.AvailabilityMode,
		); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// loadProfile carica un profilo per id. orgFilter (nil = global admin)
// vincola la lettura all'organizzazione del chiamante: oee_profiles ha una
// colonna org_id, senza il predicato un admin di un tenant leggerebbe la
// configurazione OEE di un altro.
func (h *OEEHandler) loadProfile(id int, orgFilter *int) (OEEProfile, error) {
	var p OEEProfile
	err := h.db.QueryRow(`
		SELECT p.id, p.org_id, p.name, COALESCE(p.description,''),
			p.area_id, COALESCE(a.name,''),
			p.gateway_id, p.run_time_tag_id, p.produced_tag_id, p.good_tag_id,
			p.target_pieces_per_hour, p.window_minutes, p.target_oee,
			p.display_order, p.enabled,
			COALESCE(p.respect_shifts, true), COALESCE(p.respect_maintenance, true),
			COALESCE(p.availability_mode, 'values')
		FROM oee_profiles p
		LEFT JOIN areas a ON a.id = p.area_id
		WHERE p.id = $1 AND ($2::int IS NULL OR p.org_id = $2)`, id, orgFilter,
	).Scan(
		&p.ID, &p.OrgID, &p.Name, &p.Description,
		&p.AreaID, &p.AreaName,
		&p.GatewayID, &p.RunTimeTagID, &p.ProducedTagID, &p.GoodTagID,
		&p.TargetPiecesPerHour, &p.WindowMinutes, &p.TargetOEE,
		&p.DisplayOrder, &p.Enabled,
		&p.RespectShifts, &p.RespectMaintenance,
		&p.AvailabilityMode,
	)
	return p, err
}

// ListProfiles GET /api/oee/profiles — il global admin li vede tutti,
// gli altri solo quelli della propria organizzazione (senza il predicato
// org_id la lista esponeva i profili di ogni tenant).
func (h *OEEHandler) ListProfiles(c *gin.Context) {
	orgFilter := middleware.GetOrgFilterForQuery(c)
	rows, err := h.db.Query(`
		SELECT p.id, p.org_id, p.name, COALESCE(p.description,''),
			p.area_id, COALESCE(a.name,''),
			p.gateway_id, p.run_time_tag_id, p.produced_tag_id, p.good_tag_id,
			p.target_pieces_per_hour, p.window_minutes, p.target_oee,
			p.display_order, p.enabled,
			COALESCE(p.respect_shifts, true), COALESCE(p.respect_maintenance, true),
			COALESCE(p.availability_mode, 'values')
		FROM oee_profiles p
		LEFT JOIN areas a ON a.id = p.area_id
		WHERE ($1::int IS NULL OR p.org_id = $1)
		ORDER BY p.display_order, p.name`, orgFilter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	out := []OEEProfile{}
	for rows.Next() {
		var p OEEProfile
		if err := rows.Scan(
			&p.ID, &p.OrgID, &p.Name, &p.Description,
			&p.AreaID, &p.AreaName,
			&p.GatewayID, &p.RunTimeTagID, &p.ProducedTagID, &p.GoodTagID,
			&p.TargetPiecesPerHour, &p.WindowMinutes, &p.TargetOEE,
			&p.DisplayOrder, &p.Enabled,
			&p.RespectShifts, &p.RespectMaintenance,
			&p.AvailabilityMode,
		); err == nil {
			out = append(out, p)
		}
	}
	c.JSON(http.StatusOK, out)
}

// ProfileRequest è il body di POST/PUT.
type ProfileRequest struct {
	Name                string  `json:"name" binding:"required"`
	Description         string  `json:"description,omitempty"`
	AreaID              *int    `json:"area_id,omitempty"`
	GatewayID           *int    `json:"gateway_id,omitempty"`
	RunTimeTagID        *int    `json:"run_time_tag_id,omitempty"`
	ProducedTagID       *int    `json:"produced_tag_id,omitempty"`
	GoodTagID           *int    `json:"good_tag_id,omitempty"`
	TargetPiecesPerHour float64 `json:"target_pieces_per_hour"`
	WindowMinutes       int     `json:"window_minutes"`
	TargetOEE           float64 `json:"target_oee"`
	DisplayOrder        int     `json:"display_order"`
	Enabled             *bool   `json:"enabled,omitempty"`
	RespectShifts       *bool   `json:"respect_shifts,omitempty"`
	RespectMaintenance  *bool   `json:"respect_maintenance,omitempty"`
	AvailabilityMode    string  `json:"availability_mode,omitempty"`
}

// CreateProfile POST /api/oee/profiles — admin only.
func (h *OEEHandler) CreateProfile(c *gin.Context) {
	var req ProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	orgID, ok := middleware.GetOrganizationID(c)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "organization context required"})
		return
	}
	if !h.profileRefsBelong(c.Request.Context(), orgID, &req) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tag, area or gateway not found in the organization"})
		return
	}
	if req.WindowMinutes <= 0 {
		req.WindowMinutes = 480
	}
	if req.TargetOEE <= 0 {
		req.TargetOEE = 85
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	respectShifts := true
	if req.RespectShifts != nil {
		respectShifts = *req.RespectShifts
	}
	respectMaint := true
	if req.RespectMaintenance != nil {
		respectMaint = *req.RespectMaintenance
	}

	availMode := req.AvailabilityMode
	if availMode != "alarms" {
		availMode = "values"
	}

	var id int
	err := h.db.QueryRow(`
		INSERT INTO oee_profiles (
			org_id, name, description, area_id, gateway_id,
			run_time_tag_id, produced_tag_id, good_tag_id,
			target_pieces_per_hour, window_minutes, target_oee,
			display_order, enabled, respect_shifts, respect_maintenance,
			availability_mode
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING id`,
		orgID, req.Name, req.Description, req.AreaID, req.GatewayID,
		req.RunTimeTagID, req.ProducedTagID, req.GoodTagID,
		req.TargetPiecesPerHour, req.WindowMinutes, req.TargetOEE,
		req.DisplayOrder, enabled, respectShifts, respectMaint, availMode,
	).Scan(&id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	p, err := h.loadProfile(id, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "loaded but read failed"})
		return
	}
	c.JSON(http.StatusCreated, p)
}

// UpdateProfile PUT /api/oee/profiles/:id — admin only.
func (h *OEEHandler) UpdateProfile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var req ProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.WindowMinutes <= 0 {
		req.WindowMinutes = 480
	}
	if req.TargetOEE <= 0 {
		req.TargetOEE = 85
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	respectShifts := true
	if req.RespectShifts != nil {
		respectShifts = *req.RespectShifts
	}
	respectMaint := true
	if req.RespectMaintenance != nil {
		respectMaint = *req.RespectMaintenance
	}
	availMode := req.AvailabilityMode
	if availMode != "alarms" {
		availMode = "values"
	}
	// Il predicato org_id fa sì che un profilo di un altro tenant non venga
	// toccato: 0 righe aggiornate → 404, nessuna modifica cross-org.
	orgFilter := middleware.GetOrgFilterForQuery(c)
	current, err := h.loadProfile(id, orgFilter)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	if !h.profileRefsBelong(c.Request.Context(), current.OrgID, &req) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tag, area or gateway not found in the organization"})
		return
	}
	res, err := h.db.Exec(`
		UPDATE oee_profiles SET
			name=$2, description=$3, area_id=$4, gateway_id=$5,
			run_time_tag_id=$6, produced_tag_id=$7, good_tag_id=$8,
			target_pieces_per_hour=$9, window_minutes=$10, target_oee=$11,
			display_order=$12, enabled=$13,
			respect_shifts=$14, respect_maintenance=$15,
			availability_mode=$16,
			updated_at=NOW()
		WHERE id=$1 AND ($17::int IS NULL OR org_id=$17)`,
		id, req.Name, req.Description, req.AreaID, req.GatewayID,
		req.RunTimeTagID, req.ProducedTagID, req.GoodTagID,
		req.TargetPiecesPerHour, req.WindowMinutes, req.TargetOEE,
		req.DisplayOrder, enabled, respectShifts, respectMaint, availMode, orgFilter,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	p, err := h.loadProfile(id, orgFilter)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, p)
}

// profileRefsBelong says whether the tags, area and gateway a profile names
// are the organization's. They were taken as given: a profile could be built
// on another organization's counters, and its OEE card, history and loss
// tree then showed that organization's production.
func (h *OEEHandler) profileRefsBelong(ctx context.Context, org int, req *ProfileRequest) bool {
	var tagIDs []int64
	for _, id := range []*int{req.RunTimeTagID, req.ProducedTagID, req.GoodTagID} {
		if id != nil && *id > 0 {
			tagIDs = append(tagIDs, int64(*id))
		}
	}
	var ok bool
	err := h.db.QueryRowContext(ctx, `
		SELECT
			(SELECT count(DISTINCT t.id) FROM tags t
				JOIN gateways g ON g.id = t.gateway_id
				JOIN areas a ON a.id = g.area_id
				JOIN sites s ON s.id = a.site_id
				WHERE t.id = ANY($2) AND s.org_id = $1)
				= (SELECT count(DISTINCT x) FROM unnest($2::bigint[]) x)
			AND ($3::int IS NULL OR EXISTS (
				SELECT 1 FROM areas a JOIN sites s ON s.id = a.site_id
				WHERE a.id = $3 AND s.org_id = $1))
			AND ($4::int IS NULL OR EXISTS (
				SELECT 1 FROM gateways g
				JOIN areas a ON a.id = g.area_id
				JOIN sites s ON s.id = a.site_id
				WHERE g.id = $4 AND s.org_id = $1))`,
		org, pq.Array(tagIDs), req.AreaID, req.GatewayID,
	).Scan(&ok)
	return err == nil && ok
}

// DeleteProfile DELETE /api/oee/profiles/:id — admin only.
func (h *OEEHandler) DeleteProfile(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	// Come per UpdateProfile: il predicato org_id impedisce a un admin di
	// cancellare il profilo OEE di un altro tenant (0 righe → 404).
	res, err := h.db.Exec(`DELETE FROM oee_profiles WHERE id=$1 AND ($2::int IS NULL OR org_id=$2)`,
		id, middleware.GetOrgFilterForQuery(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.Status(http.StatusNoContent)
}

// ── legacy config ──────────────────────────────────────────────────────

// legacyConfig legge i 6 settings globali oee_* per la modalità single-org.
// Quando l'admin crea anche un solo profilo, questa funzione viene smessa
// di essere usata da Snapshot/History/dashboard.
func (h *OEEHandler) legacyConfig() oeeConfig {
	return oeeConfig{
		WindowMin:     h.intSetting("oee_window_minutes", 480),
		Target:        h.floatSetting("oee_target"),
		RunTimeTagID:  h.intSetting("oee_run_time_tag", 0),
		ProducedTagID: h.intSetting("oee_produced_tag", 0),
		GoodTagID:     h.intSetting("oee_good_tag", 0),
		TargetPPH:     h.floatSetting("oee_target_pieces_per_hour"),
	}
}

// legacyAppliesTo says whether the platform's oee_* settings are org's.
//
// They are global settings, the platform administrator's: tag ids that may
// belong to any organization. Every organization without OEE profiles was
// shown an OEE computed from them — another company's production, when the
// tags were theirs. They belong to the global administrator (org nil) and,
// when the platform has a single organization, to that one: the same rule
// the hourly history job applies (soleOrganization). Everybody else has no
// OEE until they create a profile.
func (h *OEEHandler) legacyAppliesTo(org *int) bool {
	if org == nil {
		return true
	}
	sole := soleOrganization(context.Background(), h.db)
	return sole != nil && *sole == *org
}

// ── helpers ────────────────────────────────────────────────────────────

func (h *OEEHandler) intSetting(key string, def int) int {
	var raw string
	_ = h.db.QueryRow(`SELECT value FROM global_settings WHERE key = $1`, key).Scan(&raw)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func (h *OEEHandler) floatSetting(key string) float64 {
	var raw string
	_ = h.db.QueryRow(`SELECT value FROM global_settings WHERE key = $1`, key).Scan(&raw)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return f
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ── Planned Production Time (PPT) ───────────────────────────────────────
//
// PPT = window - tempo fuori turno - finestre di manutenzione.
// È il denominatore "vero" di Availability: una linea che non lavora
// di domenica non viene penalizzata; una manutenzione programmata non
// fa crollare l'OEE.
//
// Quando nessun turno è definito nel sistema, PPT = window (fallback):
// le installazioni che non hanno configurato turni continuano a vedere
// il comportamento "wall clock" di prima.

// computePPT ritorna i minuti di Planned Production Time in [start, end]:
// the window less the UNION of the stretches the line is not meant to
// produce — outside every shift (RespectShifts), the maintenance windows
// and the stops justified as planned (RespectMaintenance). A planned stop
// inside a maintenance window, or after the shift's end, is left out once:
// summing them took the overlap out twice (docs/modules/MES.md).
func (h *OEEHandler) computePPT(start, end time.Time, cfg oeeConfig) float64 {
	if !end.After(start) {
		return 0
	}
	var off []intervals.Span
	if cfg.RespectShifts {
		// The profile's organization's shifts, on the plant's clock (see
		// internal/shifts). Without shifts chosen (none, or the factory
		// default nobody chose) every hour is planned: otherwise an
		// installation without shifts would have no planned time at all.
		scope := shifts.Scope{OrgID: cfg.OrgID, All: cfg.OrgID == 0}
		list, err := shifts.Load(context.Background(), h.db, scope)
		if err == nil && len(list) > 0 && !shifts.FactoryDefault(list) {
			// On the organization's clock (its time zone, else the
			// server's), as the MES reads the same shifts.
			loc := time.Local
			if cfg.OrgID > 0 {
				loc = orgzone.Load(context.Background(), h.db, cfg.OrgID).Location(0, time.Local)
			}
			off = append(off, outsideShifts(list, start, end, loc)...)
		}
	}
	if cfg.RespectMaintenance {
		off = append(off, h.maintenanceSpans(start, end, cfg.OrgID)...)
		off = append(off, h.plannedStopSpans(start, end, &cfg)...)
	}
	return intervals.Remaining(start, end, off).Minutes()
}

// outsideShifts are the stretches of [start, end) no shift covers, the
// shifts read on the clock of loc.
func outsideShifts(list []shifts.Shift, start, end time.Time, loc *time.Location) []intervals.Span {
	var in []intervals.Span
	for _, s := range shifts.SpansIn(list, start, end, loc) {
		in = append(in, intervals.Span{From: s.From, To: s.To})
	}
	return intervals.Complement(in, start, end)
}

// isSetupWindow says whether a maintenance window is a changeover (its
// title says setup, cambio or changeover): the loss tree records it as a
// setup loss (PopulateLossEvents), so it stays planned production time —
// leaving it out of the planned time too made a loss of time that was not
// planned.
func isSetupWindow(title string) bool {
	t := strings.ToLower(title)
	return strings.Contains(t, "setup") || strings.Contains(t, "cambio") || strings.Contains(t, "changeover")
}

// maintenanceSpans are the maintenance windows (the organization's and the
// platform's) that intersect [start, end], changeovers excepted. An
// organization with the maintenance module off has no windows to leave out.
func (h *OEEHandler) maintenanceSpans(start, end time.Time, orgID int) []intervals.Span {
	if orgID > 0 && !modules.Enabled(context.Background(), h.db, orgID, modules.Maintenance) {
		return nil
	}
	rows, err := h.db.Query(`
		SELECT start_at, end_at, COALESCE(title, '') FROM maintenance_windows
		WHERE start_at < $2 AND end_at > $1
		  AND ($3 = 0 OR org_id = $3 OR org_id IS NULL)`,
		start, end, orgID,
	)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var out []intervals.Span
	for rows.Next() {
		var s intervals.Span
		var title string
		if rows.Scan(&s.From, &s.To, &title) == nil && !isSetupWindow(title) {
			out = append(out, s)
		}
	}
	return out
}

// ── dashboard integration ───────────────────────────────────────────────

// compute è il punto di ingresso per il DashboardHandler — restituisce
// la stessa OEEOverview di /api/oee.

// ── Hierarchy (Site → Area → Profile) ──────────────────────────────────

// OEEHierarchyNode è un nodo dell'albero: snapshot + figli.
type OEEHierarchyNode struct {
	NodeType string             `json:"node_type"` // "site" | "area" | "profile"
	ID       int                `json:"id"`
	Name     string             `json:"name"`
	Snapshot OEESnapshot        `json:"snapshot"`
	Children []OEEHierarchyNode `json:"children,omitempty"`
}

// OEEHierarchy GET /api/oee/hierarchy — rollup multi-livello.
// Snapshot di ogni Site = media aritmetica delle aree figlie.
// Snapshot di ogni Area = media aritmetica dei profili figli abilitati.
// Profili senza area finiscono in un nodo "Unassigned".
func (h *OEEHandler) Hierarchy(c *gin.Context) {
	profiles := h.loadEnabledProfilesFor(oeeOrg(c), plantscope.From(c))
	now := time.Now().UTC()

	// snapshot per profilo
	type profileNode struct {
		profile OEEProfile
		snap    OEESnapshot
	}
	pnodes := make([]profileNode, 0, len(profiles))
	for _, p := range profiles {
		pcfg := p.config()
		pnodes = append(pnodes, profileNode{
			profile: p,
			snap:    h.computeSnapshotAt(c.Request.Context(), now, &pcfg),
		})
	}

	// area_id → list di profili
	byArea := make(map[int][]profileNode)
	var unassigned []profileNode
	for _, pn := range pnodes {
		if pn.profile.AreaID == nil {
			unassigned = append(unassigned, pn)
		} else {
			byArea[*pn.profile.AreaID] = append(byArea[*pn.profile.AreaID], pn)
		}
	}

	// Carica metadati aree/siti.
	type areaInfo struct {
		id, siteID int
		name       string
		siteName   string
	}
	areaRows, err := h.db.Query(`
		SELECT a.id, a.site_id, a.name, s.name
		FROM areas a
		JOIN sites s ON s.id = a.site_id`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	areas := map[int]areaInfo{}
	type siteInfo struct {
		id   int
		name string
	}
	sites := map[int]siteInfo{}
	for areaRows.Next() {
		var a areaInfo
		if err := areaRows.Scan(&a.id, &a.siteID, &a.name, &a.siteName); err == nil {
			areas[a.id] = a
			sites[a.siteID] = siteInfo{id: a.siteID, name: a.siteName}
		}
	}
	areaRows.Close()

	// site_id → []area nodes (con figli profili)
	siteAreas := map[int][]OEEHierarchyNode{}
	for areaID, plist := range byArea {
		ainfo, ok := areas[areaID]
		if !ok {
			continue
		}
		areaNode := OEEHierarchyNode{
			NodeType: "area",
			ID:       areaID,
			Name:     ainfo.name,
		}
		snaps := make([]OEESnapshot, 0, len(plist))
		for _, pn := range plist {
			areaNode.Children = append(areaNode.Children, OEEHierarchyNode{
				NodeType: "profile",
				ID:       pn.profile.ID,
				Name:     pn.profile.Name,
				Snapshot: pn.snap,
			})
			snaps = append(snaps, pn.snap)
		}
		if len(snaps) > 0 {
			areaNode.Snapshot = treeRollup(snaps)
		}
		siteAreas[ainfo.siteID] = append(siteAreas[ainfo.siteID], areaNode)
	}

	// Costruisci nodi site con rollup figli. Inizializzo come slice
	// vuota (non nil) per garantire che la response JSON sia `[]`
	// invece di `null` — il frontend fa `data.sites.length` e
	// crasherebbe su null.
	siteNodes := []OEEHierarchyNode{}
	for sid, sinfo := range sites {
		areasForSite, ok := siteAreas[sid]
		if !ok {
			continue
		}
		siteNode := OEEHierarchyNode{
			NodeType: "site",
			ID:       sid,
			Name:     sinfo.name,
			Children: areasForSite,
		}
		snaps := make([]OEESnapshot, 0, len(areasForSite))
		for _, an := range areasForSite {
			snaps = append(snaps, an.Snapshot)
		}
		if len(snaps) > 0 {
			siteNode.Snapshot = treeRollup(snaps)
		}
		siteNodes = append(siteNodes, siteNode)
	}

	// Unassigned: profili senza area_id finiscono in un nodo virtuale.
	var unassignedNode *OEEHierarchyNode
	if len(unassigned) > 0 {
		node := OEEHierarchyNode{
			NodeType: "area",
			ID:       0,
			Name:     "Senza area",
		}
		snaps := make([]OEESnapshot, 0, len(unassigned))
		for _, pn := range unassigned {
			node.Children = append(node.Children, OEEHierarchyNode{
				NodeType: "profile",
				ID:       pn.profile.ID,
				Name:     pn.profile.Name,
				Snapshot: pn.snap,
			})
			snaps = append(snaps, pn.snap)
		}
		node.Snapshot = treeRollup(snaps)
		unassignedNode = &node
	}

	c.JSON(http.StatusOK, gin.H{
		"sites":      siteNodes,
		"unassigned": unassignedNode,
	})
}

// treeRollup is a site's or an area's OEE: the mean of its children that were
// planned (averageSnapshots), marked unplanned when none was.
func treeRollup(snaps []OEESnapshot) OEESnapshot {
	out := averageSnapshots(snaps, 0)
	out.AvailabilitySource, out.PerformanceSource, out.QualitySource = "rollup", "rollup", "rollup"
	return out
}
