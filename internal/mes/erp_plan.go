package mes

import "math"

// The kinds of message to an ERP.
const (
	MsgPartial    = "partial"    // what was made since the last one, the work goes on
	MsgFinal      = "final"      // the rest, the work is done
	MsgCorrection = "correction" // a difference found after the final one
	MsgReversal   = "reversal"   // a message sent before, taken back
)

// Where a message to an ERP is.
const (
	MsgSending = "sending"
	MsgSent    = "sent"
	MsgRefused = "refused" // the ERP said no, or it never left: sent again at the next run
	MsgUnknown = "unknown" // it may have arrived, no answer came: somebody checks
	MsgQueued  = "queued"  // checked, not there: sent again as it was
	MsgHandled = "handled" // settled in the ERP by hand
)

// erpMessage is a message as the plan reads it.
type erpMessage struct {
	ID         int64
	Seq        int
	Kind       string
	Final      bool
	Good       float64
	Scrap      float64
	Reverses   int64
	Reversed   bool
	Status     string
	ExternalID string
	Attempts   int
}

// counts: the ERP has it, as far as we know.
func (m *erpMessage) counts() bool { return m.Status == MsgSent || m.Status == MsgHandled }

// erpWant is what the ERP should know of an order or of an operation now.
type erpWant struct {
	Good, Scrap float64
	// Final: the work is done (closed, or completed, as confirm_on says).
	Final bool
	// Active: there is something to tell at all (it is final, or partial
	// confirmations are on and it has begun).
	Active bool
}

// told is what the ERP has been told: quantities, and whether they were final.
func told(msgs []erpMessage) (good, scrap float64, final bool) {
	for i := range msgs {
		m := &msgs[i]
		if !m.counts() {
			continue
		}
		good, scrap = good+m.Good, scrap+m.Scrap
		if m.Final && m.Kind != MsgReversal && !m.Reversed {
			final = true
		}
	}
	return round6(good), round6(scrap), final
}

func round6(f float64) float64 { return math.Round(f*1e6) / 1e6 }

// planMessage says the next message an order or an operation needs: "new"
// one, "again" (the last one, that did not arrive), "drop" (the last one is
// not wanted any more) or "" (nothing now). reversal: the ERP takes a
// message back; without it, a quantity that went down is sent as a negative
// difference. One message at a time: the plan is made again after each.
func planMessage(msgs []erpMessage, want erpWant, reversal bool) (string, *erpMessage) {
	var open *erpMessage
	seq := 0
	for i := range msgs {
		m := &msgs[i]
		if m.Seq > seq {
			seq = m.Seq
		}
		switch m.Status {
		case MsgSending, MsgUnknown:
			return "", nil // what the ERP knows is not known: wait
		case MsgRefused, MsgQueued:
			open = m
		}
	}
	if open != nil && (open.Status == MsgQueued || open.Kind == MsgReversal) {
		m := *open
		return "again", &m
	}
	next := nextMessage(msgs, want, reversal)
	switch {
	case open == nil && next == nil:
		return "", nil
	case open == nil:
		next.Seq = seq + 1
		return "new", next
	case next == nil:
		m := *open
		return "drop", &m
	}
	next.ID, next.Seq, next.Attempts, next.Status = open.ID, open.Seq, open.Attempts, open.Status
	return "again", next
}

func nextMessage(msgs []erpMessage, want erpWant, reversal bool) *erpMessage {
	if !want.Active {
		return nil
	}
	good, scrap, final := told(msgs)
	dg, ds := round6(want.Good-good), round6(want.Scrap-scrap)
	down := dg < 0 || ds < 0
	if dg == 0 && ds == 0 && (final || !want.Final) {
		return nil
	}
	if down && reversal {
		if m := reversible(msgs); m != nil {
			return &erpMessage{Kind: MsgReversal, Good: -m.Good, Scrap: -m.Scrap, Reverses: m.ID}
		}
	}
	m := &erpMessage{Kind: MsgPartial, Good: dg, Scrap: ds, Final: want.Final}
	switch {
	case final || down:
		m.Kind = MsgCorrection
	case want.Final:
		m.Kind = MsgFinal
	}
	return m
}

// reversible is the last message the ERP can take back: it has an id there
// and was not taken back yet.
func reversible(msgs []erpMessage) *erpMessage {
	for i := len(msgs) - 1; i >= 0; i-- {
		if m := &msgs[i]; m.counts() && m.Kind != MsgReversal && !m.Reversed {
			if m.ExternalID == "" {
				return nil
			}
			return m
		}
	}
	return nil
}
