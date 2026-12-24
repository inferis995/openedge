package batch

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// Report sections (internal/reports, RegisterSection): the electronic batch
// record of one batch, and the batches of a period.
const (
	SectionRecord = "batch_record"
	SectionList   = "batch_list"
)

type sectionParams struct {
	BatchID  int64 `json:"batch_id,omitempty"`
	RecipeID int   `json:"recipe_id,omitempty"`
}

func paramsOf(s *reports.Section) (sectionParams, error) {
	var p sectionParams
	if len(s.Params) == 0 {
		return p, nil
	}
	dec := json.NewDecoder(bytes.NewReader(s.Params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("params: %v", err)
	}
	return p, nil
}

func init() {
	reports.RegisterSection(SectionRecord, reports.SectionKind{NameIt: "Record di batch elettronico (EBR)", NameEn: "Electronic batch record (EBR)",
		Validate: func(s *reports.Section) error {
			p, err := paramsOf(s)
			if err == nil && p.BatchID <= 0 {
				err = fmt.Errorf("params.batch_id is required")
			}
			return err
		},
		Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
			p, err := paramsOf(s)
			if err != nil || db == nil {
				return err
			}
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM batches WHERE id = $1 AND org_id = $2`, p.BatchID, org).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("batch %d is not a batch of this organization", p.BatchID)
			}
			return nil
		},
		Render: renderRecord})
	reports.RegisterSection(SectionList, reports.SectionKind{NameIt: "Batch del periodo", NameEn: "Batches of the period",
		Validate: func(s *reports.Section) error { _, err := paramsOf(s); return err },
		Check: func(ctx context.Context, db *sql.DB, org int, s *reports.Section) error {
			p, err := paramsOf(s)
			if err != nil || db == nil || p.RecipeID == 0 {
				return err
			}
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM batch_recipes WHERE id = $1 AND org_id = $2`, p.RecipeID, org).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("recipe %d is not a recipe of this organization", p.RecipeID)
			}
			return nil
		},
		Render: renderList})
	reports.RegisterTemplate("batch-production", &reports.Definition{
		Title: "Batch di produzione", Language: "it", Vertical: "production", Orientation: "landscape",
		Header:   reports.Header{ShowOrganization: true, ShowLogo: true},
		Sections: []reports.Section{{Type: SectionList, Title: "Batch del periodo"}},
	})
}

type word struct{ lang string }

func (w word) w(it, en string) string {
	if w.lang == "en" {
		return en
	}
	return it
}

func txt(s string) reports.Cell { return reports.Cell{Text: s} }

func num(x float64, dec int) reports.Cell {
	v := x
	return reports.Cell{Text: reports.FormatNumber(x, dec, ""), Num: &v, Decimals: dec}
}

func when(t *time.Time, loc *time.Location) string {
	if t == nil {
		return "—"
	}
	return t.In(loc).Format("2006-01-02 15:04:05")
}

func gate(ctx context.Context, env *reports.SectionEnv, w word) (reports.Block, bool) {
	if env.DB == nil {
		return reports.Block{Type: reports.SectionText, Text: w.w("Nessun dato.", "No data.")}, false
	}
	if !modules.Enabled(ctx, env.DB, env.OrgID, modules.Batch) {
		return reports.Block{Type: reports.SectionText, Text: w.w("Modulo non attivo per questa organizzazione.",
			"Module switched off for this organization.")}, false
	}
	return reports.Block{}, true
}

// renderRecord is the whole record of one batch: its identity, formula,
// phases, materials and lots, deviations, signatures and every event with
// its hash, and the verification of the chain.
func renderRecord(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) { //nolint:gocyclo // one table per part of the record
	w := word{env.Language}
	if b, ok := gate(ctx, env, w); !ok {
		return b, nil
	}
	p, err := paramsOf(s)
	if err != nil {
		return reports.Block{}, err
	}
	loc := env.Zone
	if loc == nil {
		loc = time.UTC
	}
	st := &Store{DB: env.DB}
	b, err := st.GetBatch(ctx, env.OrgID, p.BatchID)
	if errors.Is(err, ErrNotFound) {
		return reports.Block{Type: reports.SectionText, Text: w.w("Batch non trovato.", "Batch not found.")}, nil
	}
	if err != nil {
		return reports.Block{}, err
	}
	ver, err := st.Verify(ctx, env.OrgID, b.ID)
	if err != nil {
		return reports.Block{}, err
	}
	events, err := st.Events(ctx, env.OrgID, b.ID)
	if err != nil {
		return reports.Block{}, err
	}
	blk := reports.Block{Type: s.Type, Title: s.Title}
	if blk.Title == "" {
		blk.Title = w.w("Record di batch ", "Batch record ") + b.Code
	}
	chain := w.w("integra: ogni evento è collegato al precedente e corrisponde al suo hash", "intact: every event is linked to the previous one and matches its hash")
	if !ver.OK {
		chain = fmt.Sprintf(w.w("NON integra dall'evento %d: %s", "NOT intact from event %d: %s"), ver.BrokenAt, ver.Reason)
	}
	ident := reports.Table{Caption: w.w("Identificazione", "Identification"), Text: true, Columns: []string{w.w("Voce", "Item"), w.w("Valore", "Value")}}
	add := func(k, v string) { ident.Rows = append(ident.Rows, []reports.Cell{txt(k), txt(v)}) }
	add(w.w("Batch", "Batch"), b.Code)
	add(w.w("Ricetta", "Recipe"), fmt.Sprintf("%s %s v%d", b.RecipeCode, b.RecipeName, b.Version))
	add(w.w("Prodotto", "Product"), b.Product)
	add(w.w("Ordine", "Order"), b.OrderCode)
	add(w.w("Quantità", "Size"), reports.FormatNumber(b.Size, 3, env.Language)+" "+b.UOM)
	add(w.w("Stato", "State"), b.Status)
	var units []string
	for up, name := range b.UnitNames {
		units = append(units, up+": "+name)
	}
	sort.Strings(units)
	add(w.w("Unità", "Units"), strings.Join(units, ", "))
	add(w.w("Creato", "Created"), b.CreatedAt.In(loc).Format("2006-01-02 15:04:05")+" — "+b.CreatedBy)
	add(w.w("Avviato", "Started"), when(b.StartedAt, loc)+" — "+b.StartedBy)
	add(w.w("Fine", "Ended"), when(b.EndedAt, loc))
	add(w.w("Rilasciato", "Released"), when(b.ReleasedAt, loc)+" — "+b.ReleasedBy)
	add(w.w("Catena degli eventi", "Event chain"), fmt.Sprintf("%d %s, head %s — %s", ver.Events, w.w("eventi", "events"), ver.Head, chain))
	blk.Tables = append(blk.Tables, ident)

	par := reports.Table{Caption: w.w("Formula", "Formula"), Columns: []string{w.w("Parametro", "Parameter"), w.w("Valore", "Value"),
		w.w("Unità", "Unit"), "Min", "Max", w.w("Origine", "Source")}}
	for i := range b.Parameters {
		x := &b.Parameters[i]
		mn, mx := "", ""
		if x.Min != nil {
			mn = fmtNum(*x.Min)
		}
		if x.Max != nil {
			mx = fmtNum(*x.Max)
		}
		par.Rows = append(par.Rows, []reports.Cell{txt(x.Name), txt(x.Value), txt(x.Unit), txt(mn), txt(mx), txt(x.Source)})
	}
	blk.Tables = append(blk.Tables, par)

	ph := reports.Table{Caption: w.w("Fasi", "Phases"), Text: true, Columns: []string{"#", w.w("Fase", "Phase"), w.w("Unità", "Unit"),
		w.w("Stato", "State"), w.w("Inizio", "Start"), w.w("Fine", "End"), w.w("Durata s", "Seconds"), w.w("Valori registrati", "Values recorded")}}
	for i := range b.Phases {
		x := &b.Phases[i]
		var rec []string
		for k, v := range x.Records {
			rec = append(rec, k+"="+v)
		}
		sort.Strings(rec)
		r := strings.Join(rec, ", ")
		if x.ConfirmedBy != "" {
			r += " (" + x.ConfirmedBy + ")"
		}
		ph.Rows = append(ph.Rows, []reports.Cell{txt(fmt.Sprint(x.Seq)), txt(x.UPName + " / " + x.OpName + " / " + x.Name), txt(x.AssetName),
			txt(x.State), txt(when(x.StartedAt, loc)), txt(when(x.EndedAt, loc)), txt(reports.FormatNumber(x.RunSeconds, 1, env.Language)), txt(r)})
	}
	blk.Tables = append(blk.Tables, ph)

	mat := reports.Table{Caption: w.w("Materiali e lotti", "Materials and lots"), Text: true, Columns: []string{w.w("Materiale", "Material"),
		w.w("Articolo", "Article"), w.w("Direzione", "Direction"), w.w("Previsto", "Planned"), w.w("Effettivo", "Actual"), w.w("Lotti", "Lots")}}
	for i := range b.Materials {
		m := &b.Materials[i]
		var lots []string
		for _, r := range m.Records {
			lots = append(lots, fmt.Sprintf("%s %s %s", r.LotCode, fmtNum(r.Quantity), r.UOM))
		}
		mat.Rows = append(mat.Rows, []reports.Cell{txt(m.Name), txt(m.Article), txt(m.Direction), txt(fmtNum(m.Planned) + " " + m.UOM),
			txt(fmtNum(m.Actual) + " " + m.UOM), txt(strings.Join(lots, "; "))})
	}
	blk.Tables = append(blk.Tables, mat)

	dev := reports.Table{Caption: w.w("Deviazioni", "Deviations"), Text: true, Columns: []string{"#", w.w("Fase", "Phase"), w.w("Tipo", "Kind"),
		w.w("Gravità", "Severity"), w.w("Descrizione", "Description"), w.w("Stato", "State"), w.w("Risoluzione", "Resolution")}}
	for i := range b.Deviations {
		d := &b.Deviations[i]
		res := d.Resolution
		if d.ClosedBy != "" {
			res += " (" + d.ClosedBy + ", " + when(d.ClosedAt, loc) + ")"
		}
		dev.Rows = append(dev.Rows, []reports.Cell{txt(fmt.Sprint(d.ID)), txt(d.PhaseKey), txt(d.Kind), txt(d.Severity), txt(d.Description),
			txt(d.Status), txt(res)})
	}
	blk.Tables = append(blk.Tables, dev)

	sig := reports.Table{Caption: w.w("Firme elettroniche", "Electronic signatures"), Text: true, Columns: []string{w.w("Azione", "Action"),
		w.w("Firmatario", "Signer"), w.w("Significato", "Meaning"), w.w("Data e ora UTC", "Date and time UTC"), w.w("Ora locale", "Local time"), "sha256"}}
	if rows, qerr := env.DB.QueryContext(ctx, `SELECT action, printed_name, username, meaning, signed_at, local_time, time_zone, record_hash
		FROM esign_signatures WHERE org_id = $1 AND (record_type = 'batch' AND record_id = $2
			OR record_type = 'batch_phase' AND record_id LIKE $2 || ':%'
			OR record_type = 'batch_recipe_version' AND record_id = $3) ORDER BY signed_at`,
		env.OrgID, fmt.Sprint(b.ID), fmt.Sprint(b.VersionID)); qerr == nil {
		for rows.Next() {
			var action, printed, user, meaning, local, zone, hash string
			var at time.Time
			if rows.Scan(&action, &printed, &user, &meaning, &at, &local, &zone, &hash) == nil {
				sig.Rows = append(sig.Rows, []reports.Cell{txt(action), txt(printed + " (" + user + ")"), txt(meaning),
					txt(at.UTC().Format("2006-01-02 15:04:05")), txt(local + " " + zone), txt(hash)})
			}
		}
		_ = rows.Close()
	}
	blk.Tables = append(blk.Tables, sig)

	ev := reports.Table{Caption: w.w("Eventi del record", "Record events"), Text: true, Columns: []string{"#", w.w("Data e ora", "Time"),
		w.w("Evento", "Event"), w.w("Fase", "Phase"), w.w("Da", "By"), w.w("Dettagli", "Details"), "hash"}}
	for i := range events {
		e := &events[i]
		d, _ := json.Marshal(e.Data)
		ds := string(d)
		if len(ds) > 300 {
			ds = ds[:300] + "…"
		}
		ev.Rows = append(ev.Rows, []reports.Cell{txt(fmt.Sprint(e.Seq)), txt(e.At.In(loc).Format("2006-01-02 15:04:05.000")), txt(e.Kind),
			txt(e.PhaseKey), txt(e.By), txt(ds), txt(shortHash(e.Hash))})
	}
	blk.Tables = append(blk.Tables, ev)
	return blk, nil
}

// shortHash is the beginning of a record's hash, whole when it is short (an
// imported record).
func shortHash(h string) string {
	if len(h) <= 16 {
		return h
	}
	return h[:16] + "…"
}

// renderList is the batches created or ended in the period.
func renderList(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
	w := word{env.Language}
	if b, ok := gate(ctx, env, w); !ok {
		return b, nil
	}
	p, err := paramsOf(s)
	if err != nil {
		return reports.Block{}, err
	}
	loc := env.Zone
	if loc == nil {
		loc = time.UTC
	}
	st := &Store{DB: env.DB}
	list, err := st.ListBatches(ctx, env.OrgID, BatchFilter{RecipeID: p.RecipeID, Limit: 1000})
	if err != nil {
		return reports.Block{}, err
	}
	t := reports.Table{Columns: []string{w.w("Batch", "Batch"), w.w("Ricetta", "Recipe"), w.w("Stato", "State"), w.w("Quantità", "Size"),
		w.w("Inizio", "Start"), w.w("Fine", "End"), w.w("Fasi", "Phases"), w.w("Deviazioni aperte", "Open deviations"), w.w("Rilasciato", "Released")}}
	for i := range list {
		b := &list[i]
		ref := b.CreatedAt
		if b.StartedAt != nil {
			ref = *b.StartedAt
		}
		inPeriod := !ref.Before(env.From) && ref.Before(env.To) || b.EndedAt != nil && !b.EndedAt.Before(env.From) && b.EndedAt.Before(env.To)
		if !inPeriod {
			continue
		}
		t.Rows = append(t.Rows, []reports.Cell{txt(b.Code), txt(fmt.Sprintf("%s v%d", b.RecipeCode, b.Version)), txt(b.Status),
			num(b.Size, 2), txt(when(b.StartedAt, loc)), txt(when(b.EndedAt, loc)), txt(fmt.Sprintf("%d/%d", b.PhasesDone, b.PhasesTotal)),
			num(float64(b.OpenDeviations), 0), txt(when(b.ReleasedAt, loc))})
	}
	blk := reports.Block{Type: s.Type, Title: s.Title, Tables: []reports.Table{t}}
	if len(t.Rows) == 0 {
		blk.Tables = nil
		blk.Text = w.w("Nessun batch nel periodo.", "No batch in the period.")
	}
	return blk, nil
}

// RecordDefinition is the report of one batch's record, for its PDF.
func RecordDefinition(b *Batch, lang string) *reports.Definition {
	params, _ := json.Marshal(sectionParams{BatchID: b.ID})
	title := "Record di batch elettronico"
	if lang == "en" {
		title = "Electronic batch record"
	}
	return &reports.Definition{Title: title + " " + b.Code, Language: lang, Vertical: "production", Orientation: "landscape",
		Header:   reports.Header{ShowOrganization: true, ShowLogo: true, Subtitle: b.RecipeCode + " " + b.RecipeName},
		Sections: []reports.Section{{Type: SectionRecord, Params: params}}}
}
