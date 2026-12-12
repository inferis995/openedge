package soe

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// SectionSOE is the report section of the sequence of events over the
// report's period.
const SectionSOE = "soe"

// SectionParams are the section's settings.
type SectionParams struct {
	SiteID   int  `json:"site_id,omitempty"`
	WindowMs int  `json:"window_ms,omitempty"` // first-out window (default 1000)
	Alarms   bool `json:"alarms,omitempty"`
}

func init() {
	reports.RegisterSection(SectionSOE, reports.SectionKind{
		NameIt: "Sequenza eventi (SOE)", NameEn: "Sequence of events (SOE)",
		Validate: func(s *reports.Section) error {
			var p SectionParams
			if len(s.Params) > 0 {
				return json.Unmarshal(s.Params, &p)
			}
			return nil
		},
		Render: func(ctx context.Context, env *reports.SectionEnv, s *reports.Section) (reports.Block, error) {
			if env.DB == nil {
				return reports.Block{Text: env.Word("Nessun dato.", "No data.")}, nil
			}
			if !modules.Enabled(ctx, env.DB, env.OrgID, modules.SOE) {
				return reports.Block{Text: env.Word("Il modulo Sequenza eventi è disattivato per questa organizzazione.",
					"The Sequence of events module is switched off for this organization.")}, nil
			}
			var p SectionParams
			if len(s.Params) > 0 {
				_ = json.Unmarshal(s.Params, &p)
			}
			if p.SiteID == 0 {
				p.SiteID = env.SiteID
			}
			if p.WindowMs <= 0 {
				p.WindowMs = 1000
			}
			list, err := Query(ctx, env.DB, env.OrgID, &Filter{From: env.From, To: env.To, SiteID: p.SiteID, Alarms: p.Alarms, Limit: 2000})
			if err != nil {
				return reports.Block{}, err
			}
			Mark(list, time.Duration(p.WindowMs)*time.Millisecond)
			return Block(list, env.Zone, env.Language, len(list) >= 2000), nil
		},
	})
}
