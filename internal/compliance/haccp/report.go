package haccp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// SectionLog is the report section of the HACCP log: the monitoring
// records, the deviations with their corrective actions (and signatures),
// the verifications and the monitoring gaps of the period.
const SectionLog = "haccp_log"

type logParams struct {
	CCPs []int `json:"ccps,omitempty"`
	// Records: "all" (default) or "deviations" (only the records out of
	// the limits, for a long period).
	Records string `json:"records,omitempty"`
}

func paramsOf(s *reports.Section) (logParams, error) {
	var p logParams
	if len(s.Params) == 0 {
		return p, nil
	}
	dec := json.NewDecoder(bytes.NewReader(s.Params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("params: %v", err)
	}
	if p.Records != "" && p.Records != "all" && p.Records != "deviations" {
		return p, errors.New("params.records is all or deviations")
	}
	if len(p.CCPs) > 200 {
		return p, errors.New("at most 200 control points")
	}
	return p, nil
}

func init() {
	reports.RegisterSection(SectionLog, reports.SectionKind{
		NameIt: "Registro HACCP", NameEn: "HACCP log",
		Validate: func(s *reports.Section) error { _, err := paramsOf(s); return err },
		Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
			p, err := paramsOf(s)
			if err != nil || len(p.CCPs) == 0 {
				return err
			}
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM haccp_ccps WHERE org_id = $1 AND id = ANY($2)`, org, pq.Array(p.CCPs)).Scan(&n); err != nil {
				return err
			}
			if n != len(p.CCPs) {
				return errors.New("every control point must belong to the organization")
			}
			return nil
		},
		Render: renderLog,
	})
	reports.RegisterTemplate("haccp-daily-log", &reports.Definition{
		Title: "Registro HACCP giornaliero", Language: "it", Vertical: "haccp", Orientation: "landscape",
		Header: reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{
			{Type: reports.SectionText, Title: "Oggetto", Text: "Registro delle attività di monitoraggio dei punti critici di controllo " +
				"(Reg. CE 852/2004, art. 5) di {{organization}}, {{period}}: registrazioni, deviazioni con le azioni correttive e la " +
				"destinazione del prodotto, verifiche."},
			{Type: SectionLog, Title: "Registro HACCP"},
			{Type: reports.SectionText, Title: "Verifica del registro", Text: "Il responsabile HACCP: ____________________    Data: __________"},
		},
	})
	// A day's HACCP log can be approved (record.approve): its content is
	// the day's records, deviations and actions.
	esign.RegisterRecord("haccp_log", func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		day, err := time.Parse("2006-01-02", id)
		if err != nil {
			return nil, 0, esign.ErrNotFound
		}
		st := &Store{DB: db}
		recs, err := st.Records(ctx, org, &RecordFilter{From: day, To: day.AddDate(0, 0, 1), Limit: 5000})
		if err != nil {
			return nil, 0, err
		}
		devs, err := st.Deviations(ctx, org, &DeviationFilter{From: day, To: day.AddDate(0, 0, 1), Limit: 2000})
		if err != nil {
			return nil, 0, err
		}
		type rec struct {
			ID     int64   `json:"id"`
			Value  float64 `json:"value"`
			Within bool    `json:"within"`
		}
		type dev struct {
			ID      int64   `json:"id"`
			Status  string  `json:"status"`
			Actions []int64 `json:"actions"`
		}
		c := struct {
			Day        string `json:"day"`
			Records    []rec  `json:"records"`
			Deviations []dev  `json:"deviations"`
		}{Day: id, Records: []rec{}, Deviations: []dev{}}
		for i := range recs {
			c.Records = append(c.Records, rec{recs[i].ID, recs[i].Value, recs[i].Within})
		}
		for i := range devs {
			x := dev{ID: devs[i].ID, Status: devs[i].Status, Actions: []int64{}}
			for j := range devs[i].Actions {
				x.Actions = append(x.Actions, devs[i].Actions[j].ID)
			}
			c.Deviations = append(c.Deviations, x)
		}
		return c, 0, nil
	})
}

func fmtNum(v float64, lang string) string { return reports.FormatNumber(v, 2, lang) }

func limits(lmin, lmax *float64, unit, lang string) string {
	switch {
	case lmin != nil && lmax != nil:
		return fmtNum(*lmin, lang) + " … " + fmtNum(*lmax, lang) + " " + unit
	case lmin != nil:
		return "≥ " + fmtNum(*lmin, lang) + " " + unit
	case lmax != nil:
		return "≤ " + fmtNum(*lmax, lang) + " " + unit
	}
	return ""
}

func txt(s string) reports.Cell { return reports.Cell{Text: s} }

// logView is what the parts of the HACCP log share: the period's
// formatting, the points chosen, their units.
type logView struct {
	env    *reports.SectionEnv
	params logParams
	want   map[int]bool
	units  map[int]string
	sel    []*CCP
	times  map[int][]time.Time
	nrec   int
}

func (v *logView) in(id int) bool { return len(v.want) == 0 || v.want[id] }

func (v *logView) at(t time.Time) string {
	if v.env.Language == "en" {
		return t.In(v.env.Zone).Format("2006-01-02 15:04")
	}
	return t.In(v.env.Zone).Format("02/01/2006 15:04")
}

// renderLog renders the HACCP log of the period.
func renderLog(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	b := reports.Block{}
	if env.DB == nil {
		b.Text = env.Word("Nessun dato.", "No data.")
		return b, nil
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.HACCP) {
		b.Text = env.Word("Il modulo HACCP è spento per questa organizzazione.", "The HACCP module is switched off for this organization.")
		return b, nil
	}
	p, err := paramsOf(s)
	if err != nil {
		return b, err
	}
	st := &Store{DB: env.DB}
	ccps, err := st.CCPs(ctx, env.OrgID)
	if err != nil {
		return b, err
	}
	v := &logView{env: env, params: p, want: map[int]bool{}, units: map[int]string{}, times: map[int][]time.Time{}}
	for _, id := range p.CCPs {
		v.want[id] = true
	}
	for i := range ccps {
		if v.in(ccps[i].ID) {
			v.sel = append(v.sel, &ccps[i])
			v.units[ccps[i].ID] = ccps[i].Unit
		}
	}
	recs, err := st.Records(ctx, env.OrgID, &RecordFilter{From: env.From, To: env.To, Limit: 5000})
	if err != nil {
		return b, err
	}
	devs, err := st.Deviations(ctx, env.OrgID, &DeviationFilter{From: env.From, To: env.To, Limit: 2000})
	if err != nil {
		return b, err
	}
	vers, err := st.Verifications(ctx, env.OrgID, 0, env.From, env.To)
	if err != nil {
		return b, err
	}
	rt := v.recordsTable(recs)
	dt, actions := v.deviations(ctx, devs)
	text := v.summary(countDevs(devs, v.in))
	if len(actions) > 0 {
		text += "\n" + strings.Join(actions, "\n")
	}
	b.Text = text
	b.Tables = []reports.Table{rt, dt}
	if vt := v.verificationsTable(vers); len(vt.Rows) > 0 {
		b.Tables = append(b.Tables, vt)
	}
	return b, nil
}

// recordsTable lists the monitoring records, oldest first, and keeps their
// times for the gaps.
func (v *logView) recordsTable(recs []Record) reports.Table {
	env, lang := v.env, v.env.Language
	rt := reports.Table{Caption: env.Word("Registrazioni di monitoraggio", "Monitoring records"), Text: true,
		Columns: []string{env.Word("Data e ora", "Date and time"), "CCP", env.Word("Valore", "Value"), env.Word("Limiti critici", "Critical limits"),
			env.Word("Esito", "Result"), env.Word("Fonte", "Source"), env.Word("Registrato da", "Recorded by")}}
	result := map[bool]string{true: env.Word("Conforme", "Within limits"), false: env.Word("NON CONFORME", "OUT OF LIMITS")}
	source := map[string]string{"auto": env.Word("automatica", "automatic"), "manual": env.Word("manuale", "manual")}
	for i := len(recs) - 1; i >= 0; i-- {
		r := &recs[i]
		if !v.in(r.CCPID) {
			continue
		}
		v.times[r.CCPID] = append(v.times[r.CCPID], r.At)
		v.nrec++
		if v.params.Records == "deviations" && r.Within {
			continue
		}
		val := r.Value
		rt.Rows = append(rt.Rows, []reports.Cell{txt(v.at(r.At)), txt(r.CCPName), {Text: fmtNum(val, lang) + " " + v.units[r.CCPID], Num: &val, Decimals: 2},
			txt(limits(r.LimitMin, r.LimitMax, v.units[r.CCPID], lang)), txt(result[r.Within]), txt(source[r.Source]), txt(r.RecordedBy)})
	}
	if len(rt.Rows) == 0 {
		rt.Rows = append(rt.Rows, []reports.Cell{txt(env.Word("Nessuna registrazione nel periodo.", "No record in the period.")), txt(""), txt(""), txt(""), txt(""), txt(""), txt("")})
	}
	return rt
}

// signatures reads the signatures of the organization's corrective actions.
func (v *logView) signatures(ctx context.Context) map[int64]esign.Signature {
	sigs := map[int64]esign.Signature{}
	rows, err := v.env.DB.QueryContext(ctx, `SELECT a.id, s.printed_name, s.username, s.meaning, s.signed_at, s.local_time, s.time_zone
		FROM haccp_corrective_actions a JOIN esign_signatures s ON s.id = a.signature_id WHERE a.org_id = $1`, v.env.OrgID)
	if err != nil {
		return sigs
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var g esign.Signature
		if rows.Scan(&id, &g.PrintedName, &g.Username, &g.Meaning, &g.SignedAt, &g.LocalTime, &g.TimeZone) == nil {
			sigs[id] = g
		}
	}
	return sigs
}

// deviations lists the deviations, and writes their corrective actions out
// in full, wrapped (a table cell would cut them): what was done, the
// product, who, the signature.
func (v *logView) deviations(ctx context.Context, devs []Deviation) (reports.Table, []string) {
	env, lang := v.env, v.env.Language
	sigs := v.signatures(ctx)
	dt := reports.Table{Caption: env.Word("Deviazioni", "Deviations"), Text: true,
		Columns: []string{env.Word("Inizio", "Start"), env.Word("Fine", "End"), "CCP", env.Word("Valore peggiore", "Worst value"),
			env.Word("Limiti", "Limits"), env.Word("Stato", "Status"), env.Word("Azioni", "Actions")}}
	status := map[string]string{"open": env.Word("AZIONE CORRETTIVA RICHIESTA", "CORRECTIVE ACTION REQUIRED"),
		"action_recorded": env.Word("azione registrata, in corso", "action recorded, ongoing"), "closed": env.Word("chiusa", "closed")}
	var lines []string
	for i := len(devs) - 1; i >= 0; i-- {
		d := &devs[i]
		if !v.in(d.CCPID) {
			continue
		}
		end := env.Word("in corso", "ongoing")
		if d.EndedAt != nil {
			end = v.at(*d.EndedAt)
		}
		dt.Rows = append(dt.Rows, []reports.Cell{txt(v.at(d.StartedAt)), txt(end), txt(d.CCPName), txt(fmtNum(d.PeakValue, lang) + " " + v.units[d.CCPID]),
			txt(limits(d.LimitMin, d.LimitMax, v.units[d.CCPID], lang)), txt(status[d.Status]), txt(strconv.Itoa(len(d.Actions)))})
		for j := range d.Actions {
			lines = append(lines, v.actionLine(d, &d.Actions[j], sigs))
		}
	}
	if len(dt.Rows) == 0 {
		dt.Rows = append(dt.Rows, []reports.Cell{txt(env.Word("Nessuna deviazione nel periodo.", "No deviation in the period.")),
			txt(""), txt(""), txt(""), txt(""), txt(""), txt("")})
	}
	return dt, lines
}

func (v *logView) actionLine(d *Deviation, a *CorrectiveAction, sigs map[int64]esign.Signature) string {
	env := v.env
	dispositions := map[string]string{"released": env.Word("rilasciato", "released"), "reworked": env.Word("rilavorato", "reworked"),
		"discarded": env.Word("eliminato", "discarded"), "held": env.Word("trattenuto", "held"), "not_applicable": env.Word("non applicabile", "not applicable")}
	who := a.PerformedByName
	if who == "" {
		who = a.PerformedBy
	}
	sig := env.Word("non firmata", "not signed")
	if g, ok := sigs[a.ID]; ok {
		sig = fmt.Sprintf("%s (%s) — %s — %s UTC / %s %s", g.PrintedName, g.Username, g.Meaning,
			g.SignedAt.UTC().Format("2006-01-02 15:04:05"), g.LocalTime, g.TimeZone)
	}
	line := fmt.Sprintf("%s %s, %s %s: %s. %s: %s", env.Word("Azione correttiva", "Corrective action"), d.CCPName,
		env.Word("deviazione del", "deviation of"), v.at(d.StartedAt), a.ActionTaken, env.Word("Prodotto", "Product"), dispositions[a.ProductDisposition])
	if a.DispositionNote != "" {
		line += " (" + a.DispositionNote + ")"
	}
	return line + fmt.Sprintf(". %s %s, %s. %s: %s.", env.Word("Eseguita da", "Performed by"), who, v.at(a.PerformedAt),
		env.Word("Firma elettronica", "Electronic signature"), sig)
}

func (v *logView) verificationsTable(vers []Verification) reports.Table {
	env := v.env
	vt := reports.Table{Caption: env.Word("Verifiche", "Verifications"), Text: true,
		Columns: []string{env.Word("Data", "Date"), "CCP", env.Word("Tipo", "Kind"), env.Word("Esito", "Result"), env.Word("Nota", "Note"), env.Word("Verificato da", "Verified by")}}
	for i := range vers {
		x := &vers[i]
		if v.in(x.CCPID) {
			vt.Rows = append(vt.Rows, []reports.Cell{txt(v.at(x.VerifiedAt)), txt(x.CCPName), txt(x.Kind), txt(x.Result), txt(x.Note), txt(x.VerifiedBy)})
		}
	}
	return vt
}

// summary counts the period and lists the monitoring gaps.
func (v *logView) summary(ndev int) string {
	env := v.env
	var gapLines []string
	for _, c := range v.sel {
		if !c.Enabled {
			continue
		}
		g := Gaps(c.ID, v.times[c.ID], time.Duration(c.IntervalMinutes)*time.Minute, env.From, minTime(env.To, time.Now()))
		if len(g) == 0 {
			continue
		}
		parts := make([]string, 0, len(g))
		for _, x := range g {
			parts = append(parts, v.at(x.From)+" → "+v.at(x.To)+" ("+strconv.Itoa(x.Minutes)+" min)")
		}
		gapLines = append(gapLines, c.Name+": "+strings.Join(parts, "; "))
	}
	text := env.Word(fmt.Sprintf("%d punti critici di controllo, %d registrazioni, %d deviazioni.", len(v.sel), v.nrec, ndev),
		fmt.Sprintf("%d critical control points, %d records, %d deviations.", len(v.sel), v.nrec, ndev))
	if len(gapLines) > 0 {
		return text + " " + env.Word("Intervalli senza registrazione oltre la frequenza prevista: ", "Gaps longer than the monitoring frequency: ") + strings.Join(gapLines, " | ")
	}
	return text + " " + env.Word("Nessun intervallo senza registrazione oltre la frequenza prevista.", "No gap longer than the monitoring frequency.")
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func countDevs(devs []Deviation, in func(int) bool) int {
	n := 0
	for i := range devs {
		if in(devs[i].CCPID) {
			n++
		}
	}
	return n
}
