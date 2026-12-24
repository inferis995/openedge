package nis2

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Incident statuses.
const (
	StatusOpen          = "open"
	StatusInvestigating = "investigating"
	StatusContained     = "contained"
	StatusRecovered     = "recovered"
	StatusClosed        = "closed"
	StatusDismissed     = "dismissed"
)

// Statuses in order.
var Statuses = []string{StatusOpen, StatusInvestigating, StatusContained, StatusRecovered, StatusClosed, StatusDismissed}

// Severities.
var Severities = []string{"low", "medium", "high", "critical"}

// Sources of an incident.
var Sources = []string{"manual", "alarm", "event", "siem", "ot_finding"}

// Errors.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	ErrTooLarge  = errors.New("file too large")
)

// ValidationError is a request the store refuses (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// IsValidation says whether err is a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

func invalid(format string, a ...interface{}) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// StateError is a request that the incident's state refuses (409).
type StateError struct{ Msg string }

func (e *StateError) Error() string { return e.Msg }

// IsState says whether err is a StateError.
func IsState(err error) bool {
	var v *StateError
	return errors.As(err, &v)
}

func oneOf(v string, list []string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Impact is what the incident did, as the notifications ask for it.
type Impact struct {
	ServicesDisrupted string   `json:"services_disrupted,omitempty"`
	UsersAffected     *int     `json:"users_affected,omitempty"`
	DurationMinutes   *int     `json:"duration_minutes,omitempty"`
	Geographic        string   `json:"geographic_spread,omitempty"` // local | regional | national | cross_border
	FinancialEUR      *float64 `json:"financial_eur,omitempty"`
	CrossBorder       *bool    `json:"cross_border,omitempty"`
	CrossBorderStates []string `json:"cross_border_states,omitempty"`
	Safety            string   `json:"safety,omitempty"` // none | potential | actual
	SafetyNote        string   `json:"safety_note,omitempty"`
	Malicious         string   `json:"malicious,omitempty"` // yes | no | unknown
	Notes             string   `json:"notes,omitempty"`
	// ACNClass: the incident's class in ACN's own taxonomy (TC-ACN), as the
	// portal asks for it; the module's categories are ENISA's.
	ACNClass string `json:"acn_class,omitempty"`

	// Personal data (GDPR Art. 33): yes | no_risk | no | unknown. no_risk is
	// a breach unlikely to result in a risk to people: not notified, but
	// documented (Art. 33(5)).
	PersonalData             string     `json:"personal_data,omitempty"`
	PersonalDataAwareAt      *time.Time `json:"personal_data_aware_at,omitempty"`
	PersonalDataNote         string     `json:"personal_data_note,omitempty"`         // whose data, which, how many
	PersonalDataConsequences string     `json:"personal_data_consequences,omitempty"` // likely consequences for them
	PersonalDataDelay        string     `json:"personal_data_delay,omitempty"`        // why it is notified after 72 hours

	// The notice to the recipients of the services: yes | no | unknown.
	RecipientsNotice string `json:"recipients_notice,omitempty"`
	RecipientsWho    string `json:"recipients_who,omitempty"`
	RecipientsAdvice string `json:"recipients_advice,omitempty"` // what they can do about it
}

// PDNoRisk is a personal data breach unlikely to result in a risk to the
// people concerned.
const PDNoRisk = "no_risk"

func (i *Impact) validate() error {
	if i.Geographic != "" && !oneOf(i.Geographic, []string{"local", "regional", "national", "cross_border"}) {
		return invalid("impact.geographic_spread: local, regional, national or cross_border")
	}
	if i.Safety != "" && !oneOf(i.Safety, []string{"none", "potential", "actual"}) {
		return invalid("impact.safety: none, potential or actual")
	}
	if i.Malicious != "" && !oneOf(i.Malicious, []string{AnsYes, AnsNo, AnsUnknown}) {
		return invalid("impact.malicious: yes, no or unknown")
	}
	if i.PersonalData != "" && !oneOf(i.PersonalData, []string{AnsYes, PDNoRisk, AnsNo, AnsUnknown}) {
		return invalid("impact.personal_data: yes, no_risk, no or unknown")
	}
	if i.PersonalData == PDNoRisk && strings.TrimSpace(i.PersonalDataNote) == "" {
		return invalid("impact.personal_data_note: say which data and why a risk is unlikely (it has to be documented)")
	}
	if i.PersonalDataAwareAt != nil && i.PersonalDataAwareAt.After(time.Now().Add(5*time.Minute)) {
		return invalid("impact.personal_data_aware_at is in the future")
	}
	if i.RecipientsNotice != "" && !oneOf(i.RecipientsNotice, []string{AnsYes, AnsNo, AnsUnknown}) {
		return invalid("impact.recipients_notice: yes, no or unknown")
	}
	for _, f := range []struct{ name, v string }{{"acn_class", i.ACNClass}, {"personal_data_note", i.PersonalDataNote},
		{"personal_data_consequences", i.PersonalDataConsequences}, {"personal_data_delay", i.PersonalDataDelay},
		{"recipients_who", i.RecipientsWho}, {"recipients_advice", i.RecipientsAdvice}} {
		if len(f.v) > 4000 {
			return invalid("impact.%s: at most 4000 characters", f.name)
		}
	}
	if i.UsersAffected != nil && *i.UsersAffected < 0 || i.DurationMinutes != nil && *i.DurationMinutes < 0 ||
		i.FinancialEUR != nil && *i.FinancialEUR < 0 {
		return invalid("impact: numbers are not negative")
	}
	if len(i.CrossBorderStates) > 40 {
		return invalid("impact.cross_border_states: at most 40")
	}
	return nil
}

// Affected says what the incident touched in words (the assets are rows of
// their own).
type Affected struct {
	Services    string `json:"services,omitempty"`
	Description string `json:"description,omitempty"`
}

// IOC is an indicator of compromise.
type IOC struct {
	Type  string `json:"type"` // ip | domain | url | hash | file | email | account | other
	Value string `json:"value"`
	Note  string `json:"note,omitempty"`
}

// IOCTypes are the accepted indicator types.
var IOCTypes = []string{"ip", "domain", "url", "hash", "file", "email", "account", "process", "other"}

// GapRef is a gap of an assessment the incident revealed.
type GapRef struct {
	Framework  string `json:"framework,omitempty"`
	QuestionID string `json:"question_id,omitempty"`
	Note       string `json:"note"`
}

// Lessons are the post-incident review.
type Lessons struct {
	Summary    string   `json:"summary,omitempty"`
	RootCause  string   `json:"root_cause,omitempty"`
	WhatWorked string   `json:"what_worked,omitempty"`
	Improve    string   `json:"improve,omitempty"`
	Gaps       []GapRef `json:"gaps,omitempty"`
	ReviewedAt *string  `json:"reviewed_at,omitempty"`
	ReviewedBy string   `json:"reviewed_by,omitempty"`
}

// Significance is the record of the significance assessment.
type Significance struct {
	Answers    map[string]string `json:"answers,omitempty"`
	Rationale  string            `json:"rationale,omitempty"`
	Suggestion *Suggestion       `json:"suggestion,omitempty"`
}

// Asset is something the incident touched. AssetID is the OT asset
// inventory's asset when that module exists; until then only the label.
type Asset struct {
	ID      int64  `json:"id,omitempty"`
	Kind    string `json:"kind"` // service | site | asset | system
	Label   string `json:"label"`
	SiteID  *int   `json:"site_id,omitempty"`
	AssetID *int64 `json:"asset_id,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Incident is an incident record.
type Incident struct {
	ID                      int64                  `json:"id"`
	OrgID                   int                    `json:"org_id"`
	Number                  string                 `json:"number"`
	Title                   string                 `json:"title"`
	Description             string                 `json:"description"`
	Status                  string                 `json:"status"`
	Severity                string                 `json:"severity"`
	Category                string                 `json:"category"`
	Subcategory             string                 `json:"subcategory"`
	RootCause               string                 `json:"root_cause"`
	Significant             *bool                  `json:"significant"`
	Significance            Significance           `json:"significance"`
	SignificanceBy          string                 `json:"significance_by,omitempty"`
	SignificanceAt          *time.Time             `json:"significance_at,omitempty"`
	Drill                   bool                   `json:"drill"`
	OccurredAt              *time.Time             `json:"occurred_at,omitempty"`
	DetectedAt              time.Time              `json:"detected_at"`
	AwareAt                 time.Time              `json:"aware_at"`
	ResolvedAt              *time.Time             `json:"resolved_at,omitempty"`
	ClosedAt                *time.Time             `json:"closed_at,omitempty"`
	IntermediateRequestedAt *time.Time             `json:"intermediate_requested_at,omitempty"`
	IntermediateDueAt       *time.Time             `json:"intermediate_due_at,omitempty"`
	ReporterID              *int                   `json:"reporter_user_id,omitempty"`
	Reporter                string                 `json:"reporter"`
	ReporterContact         string                 `json:"reporter_contact"`
	HandlerID               *int                   `json:"handler_user_id,omitempty"`
	Handler                 string                 `json:"handler,omitempty"`
	Affected                Affected               `json:"affected"`
	Impact                  Impact                 `json:"impact"`
	IOCs                    []IOC                  `json:"iocs"`
	Lessons                 Lessons                `json:"lessons"`
	Source                  string                 `json:"source"`
	SourceRef               map[string]interface{} `json:"source_ref"`
	AlarmEventID            *int64                 `json:"alarm_event_id,omitempty"`
	AssessmentID            *int64                 `json:"assessment_id,omitempty"`
	AssessmentNumber        string                 `json:"assessment_number,omitempty"`
	CreatedBy               string                 `json:"created_by"`
	CreatedAt               time.Time              `json:"created_at"`
	UpdatedAt               time.Time              `json:"updated_at"`
	Assets                  []Asset                `json:"assets"`
	Deadlines               []Deadline             `json:"deadlines"`
	Next                    *Deadline              `json:"next_deadline,omitempty"`
	Reports                 []ReportRef            `json:"reports,omitempty"`
	Timezone                string                 `json:"timezone,omitempty"`
}

// Open says whether the incident is still being handled.
func (x *Incident) Open() bool { return x.Status != StatusClosed && x.Status != StatusDismissed }

// Input creates or changes an incident: a nil field is left as it is.
type Input struct {
	Title           *string                 `json:"title"`
	Description     *string                 `json:"description"`
	Status          *string                 `json:"status"`
	Severity        *string                 `json:"severity"`
	Category        *string                 `json:"category"`
	Subcategory     *string                 `json:"subcategory"`
	RootCause       *string                 `json:"root_cause"`
	Drill           *bool                   `json:"drill"`
	OccurredAt      *time.Time              `json:"occurred_at"`
	DetectedAt      *time.Time              `json:"detected_at"`
	AwareAt         *time.Time              `json:"aware_at"`
	ResolvedAt      *time.Time              `json:"resolved_at"`
	ReporterContact *string                 `json:"reporter_contact"`
	HandlerID       *int                    `json:"handler_user_id"`
	Affected        *Affected               `json:"affected"`
	Impact          *Impact                 `json:"impact"`
	IOCs            *[]IOC                  `json:"iocs"`
	Lessons         *Lessons                `json:"lessons"`
	Assets          *[]Asset                `json:"assets"`
	Source          *string                 `json:"source"`
	SourceRef       *map[string]interface{} `json:"source_ref"`
	AssessmentID    *int64                  `json:"assessment_id"`
	// Note goes to the timeline with the change (why the status moved).
	Note string `json:"note"`
}

func trimPtr(p *string) {
	if p != nil {
		*p = strings.TrimSpace(*p)
	}
}

//nolint:gocyclo // one check per field
func (in *Input) validate(tax *Taxonomy) error {
	trimPtr(in.Title)
	trimPtr(in.Description)
	if in.Title != nil && (len(*in.Title) == 0 || len(*in.Title) > 200) {
		return invalid("title: 1 to 200 characters")
	}
	if in.Description != nil && len(*in.Description) > 20000 {
		return invalid("description: at most 20000 characters")
	}
	if in.Status != nil && !oneOf(*in.Status, Statuses) {
		return invalid("status: %s", strings.Join(Statuses, ", "))
	}
	if in.Severity != nil && !oneOf(*in.Severity, Severities) {
		return invalid("severity: low, medium, high or critical")
	}
	if in.Category != nil && *in.Category != "" {
		c, ok := tax.Category(*in.Category)
		if !ok {
			return invalid("category %q is not in the organization's taxonomy", *in.Category)
		}
		if in.Subcategory != nil && *in.Subcategory != "" && len(c.Types) > 0 {
			found := false
			for _, t := range c.Types {
				if t.Key == *in.Subcategory {
					found = true
				}
			}
			if !found {
				return invalid("subcategory %q is not a type of %q", *in.Subcategory, *in.Category)
			}
		}
	}
	if in.RootCause != nil && *in.RootCause != "" {
		if _, ok := tax.RootCause(*in.RootCause); !ok {
			return invalid("root_cause %q is not in the organization's taxonomy", *in.RootCause)
		}
	}
	if in.Source != nil && !oneOf(*in.Source, Sources) {
		return invalid("source: %s", strings.Join(Sources, ", "))
	}
	if in.Impact != nil {
		if err := in.Impact.validate(); err != nil {
			return err
		}
	}
	if in.IOCs != nil {
		if len(*in.IOCs) > 500 {
			return invalid("iocs: at most 500")
		}
		for i, x := range *in.IOCs {
			if !oneOf(x.Type, IOCTypes) {
				return invalid("iocs[%d].type: %s", i, strings.Join(IOCTypes, ", "))
			}
			if strings.TrimSpace(x.Value) == "" || len(x.Value) > 2000 {
				return invalid("iocs[%d].value: 1 to 2000 characters", i)
			}
		}
	}
	if in.Assets != nil {
		if len(*in.Assets) > 200 {
			return invalid("assets: at most 200")
		}
		for i, a := range *in.Assets {
			if a.Kind == "" {
				(*in.Assets)[i].Kind = "asset"
			} else if !oneOf(a.Kind, []string{"service", "site", "asset", "system"}) {
				return invalid("assets[%d].kind: service, site, asset or system", i)
			}
			l := strings.TrimSpace(a.Label)
			if l == "" || len(l) > 200 {
				return invalid("assets[%d].label: 1 to 200 characters", i)
			}
			(*in.Assets)[i].Label = l
		}
	}
	now := time.Now().Add(5 * time.Minute)
	for name, t := range map[string]*time.Time{"occurred_at": in.OccurredAt, "detected_at": in.DetectedAt, "aware_at": in.AwareAt, "resolved_at": in.ResolvedAt} {
		if t != nil && t.After(now) {
			return invalid("%s is in the future", name)
		}
	}
	return nil
}
