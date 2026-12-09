package qms

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// The signed actions of the module (Compliance pack, docs/modules/COMPLIANCE.md):
// approving an NC's disposition and closing a CAPA. With the esignature
// module on, both are required unless the organization says otherwise;
// with it off nothing asks for a signature.
const (
	ActionNCDisposition = "nc.disposition"
	ActionCAPAClose     = "capa.close"
	RecordNC            = "nonconformity"
	RecordCAPA          = "capa"
)

// NCRecord is an NC as its disposition is signed: what is decided about
// which quantity of what.
type NCRecord struct {
	ID          int64              `json:"id"`
	Number      string             `json:"number"`
	Title       string             `json:"title"`
	Article     string             `json:"article"`
	Lot         string             `json:"lot"`
	QtyAffected float64            `json:"qty_affected"`
	UOM         string             `json:"uom"`
	Defects     map[string]float64 `json:"defects"`
	Lines       []Line             `json:"lines"`
}

// CAPARecord is a CAPA as its closing is signed: the cause, the actions
// done, the effectiveness found.
type CAPARecord struct {
	ID            int64    `json:"id"`
	Number        string   `json:"number"`
	Title         string   `json:"title"`
	RootCause     string   `json:"root_cause"`
	NCs           []string `json:"ncs"`
	Actions       []string `json:"actions"`
	Effectiveness string   `json:"effectiveness"`
	Notes         string   `json:"effectiveness_notes"`
}

func ncRecord(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return nil, 0, esign.ErrNotFound
	}
	nc, err := (&Store{DB: db}).GetNC(ctx, org, n)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, esign.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	r := NCRecord{ID: nc.ID, Number: nc.Number, Title: nc.Title, Article: nc.Article, Lot: nc.LotCode, QtyAffected: nc.QtyAffected,
		UOM: nc.UOM, Defects: map[string]float64{}, Lines: []Line{}}
	for _, d := range nc.Defects {
		r.Defects[d.Code] += d.Qty
	}
	for _, l := range nc.Dispositions {
		r.Lines = append(r.Lines, Line{Decision: l.Decision, Qty: l.Qty, Cost: l.Cost, Notes: l.Notes})
	}
	author := 0
	if nc.ProposedByID != nil {
		author = *nc.ProposedByID
	}
	return r, author, nil
}

func capaRecord(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return nil, 0, esign.ErrNotFound
	}
	c, err := (&Store{DB: db}).GetCAPA(ctx, org, n)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, esign.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	r := CAPARecord{ID: c.ID, Number: c.Number, Title: c.Title, RootCause: c.RootCause, NCs: []string{}, Actions: []string{},
		Effectiveness: c.EffectivenessResult, Notes: c.EffectivenessNotes}
	for _, x := range c.NCs {
		r.NCs = append(r.NCs, x.Number)
	}
	for i := range c.Actions {
		a := &c.Actions[i]
		r.Actions = append(r.Actions, a.Kind+": "+a.Description+" ["+a.Status+"] "+a.Evidence)
	}
	return r, 0, nil
}

func init() {
	esign.Actions = append(esign.Actions,
		esign.ActionDef{Key: ActionNCDisposition, NameIt: "Approvazione della disposizione di una non conformità",
			NameEn: "Non-conformity disposition approval", RecordType: RecordNC,
			Meanings:        []string{esign.MeaningApproved, esign.MeaningReviewed, esign.MeaningResponsible},
			DefaultRequired: true, TwoPersonApplies: true},
		esign.ActionDef{Key: ActionCAPAClose, NameIt: "Chiusura di una CAPA", NameEn: "CAPA closing", RecordType: RecordCAPA,
			Meanings: []string{esign.MeaningApproved, esign.MeaningVerified, esign.MeaningReviewed}, DefaultRequired: true})
	esign.RegisterRecord(RecordNC, ncRecord)
	esign.RegisterRecord(RecordCAPA, capaRecord)
	customfields.Register(&customfields.Entity{Key: EntityNC, Table: "quality_nc", Module: modules.QualityNC, StateColumn: "status",
		LabelColumn: "number", TimeColumn: "created_at", Path: "/quality/nc", MemberWrites: true,
		States: []customfields.State{{Key: StatusOpen, Name: customfields.Name{It: "Aperta", En: "Open"}},
			{Key: StatusInvestigating, Name: customfields.Name{It: "In analisi", En: "Investigating"}},
			{Key: StatusDisposition, Name: customfields.Name{It: "Disposizione da approvare", En: "Disposition to approve"}},
			{Key: StatusApproved, Name: customfields.Name{It: "Disposizione approvata", En: "Disposition approved"}},
			{Key: StatusClosed, Name: customfields.Name{It: "Chiusa", En: "Closed"}},
			{Key: StatusCancelled, Name: customfields.Name{It: "Annullata", En: "Cancelled"}}},
		Name: customfields.Name{It: "Non conformità", En: "Non-conformities"},
		Description: customfields.Name{It: "Le non conformità: apertura (anche dal pannello operatore), dettaglio, elenco, report.",
			En: "Non-conformities: opening (also from the operator panel), detail, list, reports."}})
	customfields.Register(&customfields.Entity{Key: EntityCAPA, Table: "quality_capa", Module: modules.QualityNC, StateColumn: "status",
		LabelColumn: "number", TimeColumn: "created_at", Path: "/quality/capa",
		States: []customfields.State{{Key: CapaOpen, Name: customfields.Name{It: "Aperta", En: "Open"}},
			{Key: CapaAnalysis, Name: customfields.Name{It: "Analisi", En: "Analysis"}},
			{Key: CapaActions, Name: customfields.Name{It: "Azioni", En: "Actions"}},
			{Key: CapaVerification, Name: customfields.Name{It: "Verifica", En: "Verification"}},
			{Key: CapaClosed, Name: customfields.Name{It: "Chiusa", En: "Closed"}},
			{Key: CapaCancelled, Name: customfields.Name{It: "Annullata", En: "Cancelled"}}},
		Name:        customfields.Name{It: "CAPA", En: "CAPA"},
		Description: customfields.Name{It: "Le azioni correttive e preventive: dettaglio 8D, elenco, report.", En: "Corrective and preventive actions: 8D detail, list, reports."}})
}
