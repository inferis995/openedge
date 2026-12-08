package assessment

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
)

// The sign-off of an assessment is an electronic signature when the
// organization has the Compliance pack's esignature module on (required by
// default, two-person rule available: the lead assessor is the author);
// otherwise a simple approval recorded with the snapshot. The MCP server
// never signs (esign refuses its requests).
const (
	ActionApprove = "assessment.approve"
	RecordType    = "assessment"
)

func assessmentRecord(ctx context.Context, db *sql.DB, org int, id string) (interface{}, int, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return nil, 0, esign.ErrNotFound
	}
	r, author, err := (&Store{DB: db}).SignRecord(ctx, org, n)
	if errors.Is(err, ErrNotFound) {
		return nil, 0, esign.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	return r, author, nil
}

func init() {
	esign.Actions = append(esign.Actions, esign.ActionDef{Key: ActionApprove,
		NameIt: "Approvazione (firma) di un assessment di sicurezza OT", NameEn: "OT security assessment sign-off",
		RecordType: RecordType, Meanings: []string{esign.MeaningApproved, esign.MeaningReviewed, esign.MeaningResponsible},
		DefaultRequired: true, TwoPersonApplies: true})
	esign.RegisterRecord(RecordType, assessmentRecord)
}
