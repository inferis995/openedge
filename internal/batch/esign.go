package batch

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
)

// Electronic signatures of batch control (21 CFR Part 11, docs/modules/COMPLIANCE.md):
// the approval of a master recipe version, the commands given a batch, the
// confirmation of a phase, and the release of a batch record. Each one is
// an action of the signature catalog an organization switches on and
// configures like the others; the approval and the release are required
// by default (they are the signatures a GMP batch record is about), with
// the two-person rule: the author of a version does not approve it, the
// one who started a batch does not release its record.
const (
	ActionRecipeApprove = "batch_recipe.approve"
	ActionCommand       = "batch.command"
	ActionConfirm       = "batch.confirm"
	ActionRelease       = "batch.release"
)

// Record types the signatures link to.
const (
	RecordVersion = "batch_recipe_version"
	RecordBatch   = "batch"
	RecordPhase   = "batch_phase"
)

func init() {
	esign.Actions = append(esign.Actions,
		esign.ActionDef{Key: ActionRecipeApprove, NameIt: "Approvazione di una versione di ricetta master (batch)",
			NameEn: "Master recipe version approval (batch)", RecordType: RecordVersion,
			Meanings:        []string{esign.MeaningApproved, esign.MeaningReviewed, esign.MeaningReleased},
			DefaultRequired: true, DefaultTwoPerson: true, TwoPersonApplies: true},
		esign.ActionDef{Key: ActionCommand, NameIt: "Comando a un batch (avvio, sospensione, ripresa, arresto, annullamento)",
			NameEn: "Batch command (start, hold, restart, stop, abort)", RecordType: RecordBatch,
			Meanings: []string{esign.MeaningPerformed, esign.MeaningApproved, esign.MeaningResponsible}},
		esign.ActionDef{Key: ActionConfirm, NameIt: "Conferma di una fase di batch da parte dell'operatore",
			NameEn: "Operator confirmation of a batch phase", RecordType: RecordPhase,
			Meanings: []string{esign.MeaningPerformed, esign.MeaningVerified, esign.MeaningResponsible}},
		esign.ActionDef{Key: ActionRelease, NameIt: "Revisione e rilascio del record di batch elettronico",
			NameEn: "Electronic batch record review and release", RecordType: RecordBatch,
			Meanings:        []string{esign.MeaningReleased, esign.MeaningReviewed, esign.MeaningApproved},
			DefaultRequired: true, DefaultTwoPerson: true, TwoPersonApplies: true},
	)
	esign.RegisterRecord(RecordVersion, func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 {
			return nil, 0, esign.ErrNotFound
		}
		v, err := (&Store{DB: db}).VersionByID(ctx, org, n)
		if errors.Is(err, ErrNotFound) {
			return nil, 0, esign.ErrNotFound
		}
		if err != nil {
			return nil, 0, err
		}
		author := 0
		if v.AuthorID != nil {
			author = *v.AuthorID
		}
		return v.Content(), author, nil
	})
	esign.RegisterRecord(RecordBatch, func(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= 0 {
			return nil, 0, esign.ErrNotFound
		}
		c, author, err := (&Store{DB: db}).ReleaseContentOf(ctx, org, n)
		if errors.Is(err, ErrNotFound) {
			return nil, 0, esign.ErrNotFound
		}
		return c, author, err
	})
}
