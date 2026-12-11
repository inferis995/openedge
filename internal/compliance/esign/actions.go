// Package esign is the electronic signatures of the Compliance pack
// (docs/modules/COMPLIANCE.md): 21 CFR Part 11 §11.50, §11.70, §11.100, §11.200 and
// EU GMP Annex 11 §14.
//
// An organization chooses which actions need a signature. Such an action is
// refused (428, code "signature_required") until the request carries one:
// the signer's password and, when the account has MFA, a TOTP code, entered
// again inside the action, a meaning (approved, reviewed, performed…) and
// optionally a reason. The signature records the printed name of the signer,
// the date and time in UTC and in the organization's zone, the meaning, and
// the hash of the record it signs; it is written, with an audit record, in
// one transaction, and never changed. With the two-person rule the author
// of a record cannot be the one who approves it.
//
// Signatures are made by people: a request from the MCP server, an API key
// or a delegated OAuth token is refused whatever it carries.
package esign

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// Action keys.
const (
	ActionRecipeRelease    = "recipe.release"
	ActionRecipeLoad       = "recipe.load"
	ActionTagWrite         = "tag.write"
	ActionAlarmClose       = "alarm.close"
	ActionOrderComplete    = "order.complete"
	ActionHACCPCorrective  = "haccp.corrective_action"
	ActionRecordApprove    = "record.approve"
	ActionAccessReviewSign = "access_review.sign"
	ActionWorkOrderClose   = "workorder.close"
)

// Meanings a signature can carry (§11.50(a)(3)).
const (
	MeaningApproved    = "approved"
	MeaningReviewed    = "reviewed"
	MeaningPerformed   = "performed"
	MeaningVerified    = "verified"
	MeaningReleased    = "released"
	MeaningResponsible = "responsible"
)

// AllMeanings lists every meaning, in display order.
var AllMeanings = []string{MeaningApproved, MeaningReviewed, MeaningPerformed, MeaningVerified, MeaningReleased, MeaningResponsible}

// ActionDef is an action that can require a signature.
type ActionDef struct {
	Key    string `json:"key"`
	NameIt string `json:"name_it"`
	NameEn string `json:"name_en"`
	// RecordType is the kind of record the signature is linked to.
	RecordType string `json:"record_type"`
	// Meanings allowed unless the organization narrows them; the first is
	// the default offered.
	Meanings []string `json:"meanings"`
	// DefaultRequired: required when the organization has not decided.
	DefaultRequired bool `json:"default_required"`
	// DefaultTwoPerson: the two-person rule unless decided otherwise.
	DefaultTwoPerson bool `json:"default_two_person"`
	// TwoPersonApplies: the action has an author distinct from its signer.
	TwoPersonApplies bool `json:"two_person_applies"`
	// Scoped: the setting can name the tags it covers (GxP tags).
	Scoped bool `json:"scoped"`
}

// Actions is the catalog of actions, in display order.
var Actions = []ActionDef{
	{Key: ActionRecipeRelease, NameIt: "Rilascio (approvazione) di una ricetta", NameEn: "Recipe release (approval)",
		RecordType: "recipe", Meanings: []string{MeaningApproved, MeaningReviewed, MeaningReleased},
		DefaultTwoPerson: true, TwoPersonApplies: true},
	{Key: ActionRecipeLoad, NameIt: "Caricamento di una ricetta sui PLC", NameEn: "Recipe load to the PLCs",
		RecordType: "recipe", Meanings: []string{MeaningPerformed, MeaningApproved, MeaningResponsible}, TwoPersonApplies: true},
	{Key: ActionTagWrite, NameIt: "Scrittura di un setpoint su un tag GxP", NameEn: "Setpoint write on a GxP tag",
		RecordType: "tag_write", Meanings: []string{MeaningPerformed, MeaningApproved, MeaningResponsible}, Scoped: true},
	{Key: ActionAlarmClose, NameIt: "Chiusura di un allarme", NameEn: "Alarm close",
		RecordType: "alarm", Meanings: []string{MeaningReviewed, MeaningApproved, MeaningPerformed}},
	{Key: ActionOrderComplete, NameIt: "Completamento o chiusura di un ordine/lotto", NameEn: "Order/batch completion or closing",
		RecordType: "production_order", Meanings: []string{MeaningApproved, MeaningReviewed, MeaningPerformed, MeaningReleased}},
	{Key: ActionWorkOrderClose, NameIt: "Chiusura di un ordine di lavoro di manutenzione (CMMS)", NameEn: "Maintenance work order closing (CMMS)",
		RecordType: "cmms_work_order", Meanings: []string{MeaningVerified, MeaningApproved, MeaningReviewed},
		TwoPersonApplies: true},
	{Key: ActionHACCPCorrective, NameIt: "Azione correttiva HACCP", NameEn: "HACCP corrective action",
		RecordType: "haccp_deviation", Meanings: []string{MeaningPerformed, MeaningVerified, MeaningApproved, MeaningResponsible},
		DefaultRequired: true},
	{Key: ActionRecordApprove, NameIt: "Approvazione di un record (report, registro HACCP, pacchetto di convalida…)", NameEn: "Record approval (report, HACCP log, validation pack…)",
		RecordType: "", Meanings: []string{MeaningApproved, MeaningReviewed, MeaningVerified, MeaningReleased},
		DefaultRequired: true, DefaultTwoPerson: true, TwoPersonApplies: true},
	{Key: ActionAccessReviewSign, NameIt: "Firma della revisione periodica degli accessi", NameEn: "Periodic access review sign-off",
		RecordType: "access_review", Meanings: []string{MeaningReviewed, MeaningApproved}, DefaultRequired: true},
}

// Action returns an action of the catalog.
func Action(key string) (ActionDef, bool) {
	for i := range Actions {
		a := &Actions[i]
		if a.Key == key {
			return *a, true
		}
	}
	return ActionDef{}, false
}

// ValidMeaning reports whether m is a meaning at all.
func ValidMeaning(m string) bool {
	for _, x := range AllMeanings {
		if x == m {
			return true
		}
	}
	return false
}

// RecordHash is the SHA-256 of a record's content in canonical JSON:
// encoding/json orders map keys, and a struct's fields come in declaration
// order, so the same content always gives the same hash.
func RecordHash(content interface{}) string {
	raw, err := json.Marshal(content)
	if err != nil {
		raw = []byte("null")
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
