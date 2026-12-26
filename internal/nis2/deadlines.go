// Package nis2 is the incident module of the "Sicurezza OT e NIS2" pack
// (docs/modules/NIS2_INCIDENTS.md): significant-incident handling and the
// reporting timeline of Art. 23(4) of Directive (EU) 2022/2555 and of
// art. 25 of the Italian D.Lgs. 138/2024, with the two duties that go with
// it: the notification of a personal data breach (GDPR Art. 33) and the
// notice to the recipients of the services.
//
// It is a tool, not legal advice: the timeline is worked out from the
// record, the user decides whether an incident is significant and submits
// every notification by hand on the national authority's platform (there
// is no public API to send it from here), then records when and with what
// protocol number. What was sent is kept as a frozen, hashed snapshot.
package nis2

import (
	"fmt"
	"sort"
	"time"
)

// Reporting stages (Art. 23(4)(a)–(e) NIS2; art. 25 c. 5 D.Lgs. 138/2024).
const (
	StageEarlyWarning = "early_warning" // (a) within 24 h of becoming aware
	StageNotification = "notification"  // (b) within 72 h of becoming aware
	StageIntermediate = "intermediate"  // (c) on request of the CSIRT / authority
	StageFinal        = "final"         // (d) within one month of the notification
	StageProgress     = "progress"      // (e) every month while still ongoing at the final report's date
)

// Notices that are not the CSIRT's: their own recipient, their own clock.
const (
	StageGDPR       = "gdpr"       // personal data breach, to the data protection authority (GDPR Art. 33)
	StageRecipients = "recipients" // to the recipients of the services the incident can affect
)

// Stages in the order they are due.
var Stages = []string{StageEarlyWarning, StageNotification, StageIntermediate, StageProgress, StageFinal, StageGDPR, StageRecipients}

// ToCSIRT says whether a stage is a report to the CSIRT (so that sending
// it is treating the incident as significant).
func ToCSIRT(stage string) bool { return stage != StageGDPR && stage != StageRecipients }

// ValidStage says whether s is a stage.
func ValidStage(s string) bool {
	for _, x := range Stages {
		if x == s {
			return true
		}
	}
	return false
}

// Deadline states.
const (
	DeadlinePending   = "pending"   // not due yet
	DeadlineOverdue   = "overdue"   // due and not submitted
	DeadlineMet       = "met"       // submitted on time
	DeadlineLate      = "late"      // submitted after the deadline
	DeadlineWaiting   = "waiting"   // its date depends on something not happened yet
	DeadlineCondition = "condition" // due only if a condition holds (progress report)
	DeadlineToSend    = "to_send"   // to send without undue delay: no fixed date
)

// EarlyWarningWithin and NotificationWithin are the periods of Art.
// 23(4)(a) and (b), counted from becoming aware of the significant
// incident.
const (
	EarlyWarningWithin = 24 * time.Hour
	NotificationWithin = 72 * time.Hour
)

// GDPRWithin is the period of Art. 33(1) GDPR, counted from becoming aware
// of the personal data breach.
const GDPRWithin = 72 * time.Hour

// maxProgressReports bounds the monthly series: an incident nobody closed
// is not a reason to list a deadline a month for ever (ten years).
const maxProgressReports = 120

// Submission is a report already sent at a stage.
type Submission struct {
	Stage string
	At    time.Time
}

// TimelineInput is what the reporting timeline is worked out from.
type TimelineInput struct {
	AwareAt time.Time
	// ResolvedAt: when handling of the incident ended (recovered); nil
	// while ongoing.
	ResolvedAt *time.Time
	// IntermediateDue: the date the CSIRT asked an intermediate report
	// for; nil when nobody asked.
	IntermediateDue *time.Time
	Submissions     []Submission
	// Significant: nil while undecided (the clock runs anyway: Art. 23
	// counts from awareness, not from the decision), false when it was
	// judged not significant (no reporting duty).
	Significant *bool
	// Loc is the organization's time zone: a period in months is counted
	// on its calendar (internal/orgzone).
	Loc *time.Location
	Now time.Time
}

// Deadline is one stage of the timeline.
type Deadline struct {
	Stage string     `json:"stage"`
	DueAt *time.Time `json:"due_at,omitempty"`
	// Provisional: the date is an estimate from something not happened
	// yet (the final report before the notification is sent).
	Provisional bool       `json:"provisional,omitempty"`
	State       string     `json:"state"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	// Remaining until due (negative when overdue), in seconds; nil
	// without a date.
	RemainingSeconds *int64 `json:"remaining_seconds,omitempty"`
	// Basis explains the date in words (for the UI and the drafts).
	Basis string `json:"basis"`
	// Required: false for a stage that is due only on request or on a
	// condition.
	Required bool `json:"required"`
}

// AddMonths adds whole calendar months to t on the calendar of loc,
// keeping the wall-clock time. When the target month has no such day the
// period ends on the last day of that month (31 January + 1 month = 28 or
// 29 February), never spilling into the month after as time.AddDate
// would. The result is the same instant or earlier than a reading that
// lets the period run to the end of that day, so a deadline worked out
// here is never later than the legal one. Across a change of daylight
// saving time the wall-clock time is kept (the offset changes).
func AddMonths(t time.Time, months int, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	l := t.In(loc)
	y, m, d := l.Date()
	hh, mm, ss := l.Clock()
	ns := l.Nanosecond()
	target := time.Date(y, m+time.Month(months), 1, 0, 0, 0, 0, loc)
	ty, tm, _ := target.Date()
	last := daysIn(ty, tm, loc)
	if d > last {
		d = last
	}
	return time.Date(ty, tm, d, hh, mm, ss, ns, loc)
}

func daysIn(y int, m time.Month, loc *time.Location) int {
	return time.Date(y, m+1, 0, 12, 0, 0, 0, loc).Day()
}

// latest returns the latest submission of a stage.
func latest(subs []Submission, stage string) *time.Time {
	var out *time.Time
	for i := range subs {
		if subs[i].Stage == stage {
			at := subs[i].At
			if out == nil || at.After(*out) {
				out = &at
			}
		}
	}
	return out
}

// first returns the first submission of a stage: the one that counts
// against its deadline.
func first(subs []Submission, stage string) *time.Time {
	var out *time.Time
	for i := range subs {
		if subs[i].Stage == stage {
			at := subs[i].At
			if out == nil || at.Before(*out) {
				out = &at
			}
		}
	}
	return out
}

func (d *Deadline) settle(now time.Time) {
	if d.SubmittedAt != nil {
		if d.DueAt == nil || !d.SubmittedAt.After(*d.DueAt) {
			d.State = DeadlineMet
		} else {
			d.State = DeadlineLate
		}
		return
	}
	if d.DueAt == nil {
		if d.State == "" {
			d.State = DeadlineWaiting
		}
		return
	}
	r := int64(d.DueAt.Sub(now) / time.Second)
	d.RemainingSeconds = &r
	if d.State == DeadlineCondition {
		return
	}
	if now.After(*d.DueAt) {
		d.State = DeadlineOverdue
	} else {
		d.State = DeadlinePending
	}
}

// Timeline works out the reporting deadlines of Art. 23(4) NIS2 (art. 25
// D.Lgs. 138/2024):
//
//   - early warning: awareness + 24 h;
//   - incident notification: awareness + 72 h;
//   - intermediate report: on request, by the date asked;
//   - final report: one month after the notification was submitted
//     (provisional, from the notification's deadline, until it is);
//   - progress reports: if the incident is still being handled when the
//     final report is due, one at that date and then one every month while
//     handling goes on (art. 25 c. 5 lett. e) D.Lgs. 138/2024; the
//     Directive alone asks for one), and the final report one month after
//     handling ends.
//
// Periods in hours are elapsed time from the instant of awareness (a
// change of daylight saving time does not move them); a period in months
// is counted on the organization's calendar (AddMonths). An incident
// judged not significant has no deadlines.
func Timeline(in *TimelineInput) []Deadline {
	if in.Significant != nil && !*in.Significant {
		return []Deadline{}
	}
	loc := in.Loc
	if loc == nil {
		loc = time.UTC
	}
	now := in.Now
	aware := in.AwareAt
	out := make([]Deadline, 0, 5)

	ew := aware.Add(EarlyWarningWithin)
	d := Deadline{Stage: StageEarlyWarning, DueAt: &ew, Required: true, Basis: "aware_at + 24h",
		SubmittedAt: first(in.Submissions, StageEarlyWarning)}
	d.settle(now)
	out = append(out, d)

	nt := aware.Add(NotificationWithin)
	notifSent := first(in.Submissions, StageNotification)
	d = Deadline{Stage: StageNotification, DueAt: &nt, Required: true, Basis: "aware_at + 72h", SubmittedAt: notifSent}
	d.settle(now)
	out = append(out, d)

	d = Deadline{Stage: StageIntermediate, Basis: "on_request", SubmittedAt: latest(in.Submissions, StageIntermediate)}
	if in.IntermediateDue != nil {
		due := *in.IntermediateDue
		d.DueAt, d.Required, d.Basis = &due, true, "requested"
	} else {
		d.State = DeadlineWaiting
	}
	d.settle(now)
	out = append(out, d)

	// The final report counts from the notification actually submitted;
	// until then from its deadline, as an estimate.
	base := nt
	provisional := true
	if notifSent != nil {
		base, provisional = *notifSent, false
	}
	finalBase := AddMonths(base, 1, loc)
	finalSent := first(in.Submissions, StageFinal)
	ongoingAtBase := in.ResolvedAt == nil || in.ResolvedAt.After(finalBase)
	if finalSent != nil && !finalSent.After(finalBase) {
		// Final report sent in time: no progress report is needed.
		ongoingAtBase = false
	}
	if ongoingAtBase {
		out = append(out, progressDeadlines(in, base, provisional, finalSent, loc)...)
		f := Deadline{Stage: StageFinal, Required: true, Basis: "end of handling + 1 month", SubmittedAt: finalSent}
		switch {
		case in.ResolvedAt != nil:
			fd := AddMonths(*in.ResolvedAt, 1, loc)
			f.DueAt = &fd
		case !now.After(finalBase):
			// Still ongoing, before the final report's date: it is due then
			// if handling ends by then, otherwise the progress report is.
			fd := finalBase
			f.DueAt, f.Provisional = &fd, provisional
			f.Basis = "notification + 1 month (if handling ends by then)"
		default:
			// Not known until handling ends; the progress report's date is
			// the earliest it can be.
			f.State = DeadlineWaiting
			f.Basis = "end of handling + 1 month (handling still ongoing)"
		}
		f.settle(now)
		out = append(out, f)
	} else {
		fd := finalBase
		f := Deadline{Stage: StageFinal, DueAt: &fd, Provisional: provisional, Required: true, Basis: "notification + 1 month",
			SubmittedAt: finalSent}
		f.settle(now)
		out = append(out, f)
	}
	return out
}

// progressDeadlines is the monthly series of progress reports of an
// incident still being handled one month after its notification: every date
// already passed and the next one, until handling ends or the final report
// is sent. The first is conditional before its date (the final report is due
// then, if handling ends in time).
func progressDeadlines(in *TimelineInput, base time.Time, provisional bool, finalSent *time.Time, loc *time.Location) []Deadline {
	var out []Deadline
	for k := 1; k <= maxProgressReports; k++ {
		due := AddMonths(base, k, loc)
		if k > 1 && (in.ResolvedAt != nil && !due.Before(*in.ResolvedAt) || finalSent != nil && !due.Before(*finalSent)) {
			break
		}
		d := Deadline{Stage: StageProgress, DueAt: &due, Provisional: provisional, Required: true,
			Basis: fmt.Sprintf("notification + %d months, while still ongoing", k)}
		if k == 1 {
			d.Basis = "notification + 1 month, if still ongoing"
			d.Required = in.ResolvedAt != nil || in.Now.After(due)
		}
		out = append(out, d)
		if due.After(in.Now) {
			break
		}
	}
	matchProgress(out, base, in.Submissions)
	for i := range out {
		if !out[i].Required {
			out[i].State = DeadlineCondition
		}
		out[i].settle(in.Now)
	}
	return out
}

// matchProgress says which progress report answers which month: one sent
// after dates that passed without a report answers them all, late (it says
// where things stand now); otherwise it answers the month it was sent in. A
// second report in the same month does not count for the next one.
func matchProgress(ds []Deadline, base time.Time, subs []Submission) {
	var sent []time.Time
	for _, s := range subs {
		if s.Stage == StageProgress {
			sent = append(sent, s.At)
		}
	}
	sort.Slice(sent, func(i, j int) bool { return sent[i].Before(sent[j]) })
	next := 0 // the first date without a report
	for i := range sent {
		at := &sent[i]
		late := false
		for next < len(ds) && ds[next].DueAt.Before(*at) {
			ds[next].SubmittedAt = at
			next++
			late = true
		}
		if late || next >= len(ds) {
			continue
		}
		opens := base
		if next > 0 {
			opens = *ds[next-1].DueAt
		}
		if at.After(opens) {
			ds[next].SubmittedAt = at
			next++
		}
	}
}

// DutiesInput is what the notices that are not the CSIRT's are worked out
// from.
type DutiesInput struct {
	// BreachAwareAt: when the organization became aware that personal data
	// were breached (the incident's awareness when it did not say).
	BreachAwareAt    time.Time
	PersonalData     string // Impact.PersonalData
	RecipientsNotice string // Impact.RecipientsNotice
	Significant      *bool
	Submissions      []Submission
	Now              time.Time
}

// Duties are the notices that go with an incident and are not the CSIRT's:
//
//   - gdpr: a personal data breach is notified to the data protection
//     authority within 72 hours of becoming aware of it (GDPR Art. 33(1)),
//     unless it is unlikely to result in a risk to people. It has nothing to
//     do with the incident being significant for NIS2: a stolen laptop with
//     the payroll is not, and has to be notified;
//   - recipients: the recipients of the services a significant incident can
//     affect are told without undue delay: no fixed date.
//
// A question not answered yet is shown as a condition, so that it is asked: the
// one on personal data also when the incident is not significant.
func Duties(in *DutiesInput) []Deadline {
	var out []Deadline
	judgedOut := in.Significant != nil && !*in.Significant
	if sent := first(in.Submissions, StageGDPR); sent != nil || in.PersonalData == AnsYes ||
		in.PersonalData == AnsUnknown || in.PersonalData == "" {
		due := in.BreachAwareAt.Add(GDPRWithin)
		d := Deadline{Stage: StageGDPR, DueAt: &due, SubmittedAt: sent, Required: in.PersonalData == AnsYes, Basis: "personal data breach + 72h"}
		if !d.Required {
			d.State, d.Basis = DeadlineCondition, "personal data breach + 72h, if personal data are involved"
		}
		d.settle(in.Now)
		out = append(out, d)
	}
	sent := first(in.Submissions, StageRecipients)
	if sent == nil && (judgedOut || in.RecipientsNotice == AnsNo) {
		return out
	}
	d := Deadline{Stage: StageRecipients, SubmittedAt: sent, Required: in.RecipientsNotice == AnsYes, State: DeadlineToSend, Basis: "without undue delay"}
	if !d.Required {
		d.State, d.Basis = DeadlineCondition, "without undue delay, if the services are affected"
	}
	d.settle(in.Now)
	return append(out, d)
}

// Next is the first deadline that still asks for something: overdue
// first, then the earliest pending one.
func Next(ds []Deadline) *Deadline {
	var best *Deadline
	for i := range ds {
		d := &ds[i]
		if d.State != DeadlineOverdue && d.State != DeadlinePending {
			continue
		}
		if d.DueAt == nil {
			continue
		}
		if best == nil || d.DueAt.Before(*best.DueAt) {
			best = d
		}
	}
	return best
}
