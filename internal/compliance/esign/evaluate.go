package esign

import (
	"errors"
	"net/http"

	"github.com/ralph/industrial-edge-middleware/internal/auth"
)

// Refusal codes: why a signature was not made. Each is the "code" of the
// answer the API gives.
const (
	CodeRequired       = "signature_required"        // 428: the action needs a signature, none was given
	CodeNotInteractive = "signature_not_interactive" // MCP, API key, OAuth token: no human re-authenticated
	CodeSharedAccount  = "signature_shared_account"  // a shared account cannot sign (§11.100(a))
	CodeMeaning        = "signature_meaning"         // no meaning, or one the action does not allow
	CodeTwoPerson      = "signature_two_person"      // the author cannot approve their own record
	CodeReauth         = "signature_reauth_failed"   // wrong password or MFA code
	CodeMFARequired    = "signature_mfa_required"    // the account has MFA: the code is needed too
	CodeLocked         = "signature_account_locked"  // too many failures
	CodeUnknownUser    = "signature_unknown_user"
)

// Refusal is a signature not made, with the HTTP status to answer.
type Refusal struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"error"`
}

func (r *Refusal) Error() string { return r.Message }

// Step is a state of the signing flow, in order.
type Step string

// The flow: who asks, with which account, for what meaning, on whose
// record, proving who they are. The first step that fails ends it.
const (
	StepInteractive Step = "interactive"
	StepAccount     Step = "account"
	StepMeaning     Step = "meaning"
	StepTwoPerson   Step = "two_person"
	StepReauth      Step = "reauthenticate"
	StepSigned      Step = "signed"
)

// Attempt is everything the flow decides on, except the credentials, which
// the reauthenticate function checks.
type Attempt struct {
	Setting       Setting
	SignerID      int
	AuthorID      int // 0: the record has no known author
	Meaning       string
	Interactive   bool
	SharedAccount bool
	ForbidShared  bool
}

// Evaluate runs the signing flow. reauth checks the password (and the MFA
// code); it is only called once every other step passed, so a refused
// signature never spends the account's lockout budget for nothing. It
// returns the step reached (StepSigned on success) and the refusal.
func Evaluate(a *Attempt, reauth func() error) (Step, *Refusal) {
	if !a.Interactive {
		return StepInteractive, &Refusal{Status: http.StatusForbidden, Code: CodeNotInteractive,
			Message: "electronic signatures require an interactive session: a person re-entering their password (and MFA code); not the MCP server, an API key or a delegated token"}
	}
	if a.SharedAccount && a.ForbidShared {
		return StepAccount, &Refusal{Status: http.StatusForbidden, Code: CodeSharedAccount,
			Message: "this account is marked as shared: a signature must belong to one person"}
	}
	if !a.Setting.allows(a.Meaning) {
		return StepMeaning, &Refusal{Status: http.StatusBadRequest, Code: CodeMeaning,
			Message: "the meaning of the signature is missing or not allowed for this action"}
	}
	if a.Setting.TwoPerson && a.AuthorID > 0 && a.AuthorID == a.SignerID {
		return StepTwoPerson, &Refusal{Status: http.StatusForbidden, Code: CodeTwoPerson,
			Message: "two-person rule: the author of this record cannot sign it; another person must"}
	}
	if err := reauth(); err != nil {
		switch {
		case errors.Is(err, auth.ErrReauthMFARequired):
			return StepReauth, &Refusal{Status: http.StatusForbidden, Code: CodeMFARequired, Message: err.Error()}
		case errors.Is(err, auth.ErrReauthLocked):
			return StepReauth, &Refusal{Status: http.StatusForbidden, Code: CodeLocked, Message: err.Error()}
		case errors.Is(err, auth.ErrReauthNoUser):
			return StepReauth, &Refusal{Status: http.StatusForbidden, Code: CodeUnknownUser, Message: err.Error()}
		case errors.Is(err, auth.ErrReauthPassword), errors.Is(err, auth.ErrReauthMFA):
			return StepReauth, &Refusal{Status: http.StatusForbidden, Code: CodeReauth, Message: err.Error()}
		default:
			return StepReauth, &Refusal{Status: http.StatusInternalServerError, Code: CodeReauth, Message: "re-authentication could not be checked"}
		}
	}
	return StepSigned, nil
}

// Setting is an organization's decision about one action.
type Setting struct {
	Action    string   `json:"action"`
	Required  bool     `json:"required"`
	TwoPerson bool     `json:"two_person"`
	Meanings  []string `json:"meanings"`
	// TagIDs narrows tag.write to these tags (the GxP tags); empty: all.
	TagIDs []int `json:"tag_ids"`
	// RequireRelease: recipe.load only for a recipe whose current content
	// carries a recipe.release signature.
	RequireRelease bool   `json:"require_release,omitempty"`
	Stored         bool   `json:"stored"`
	UpdatedBy      string `json:"updated_by,omitempty"`
}

// DefaultSetting is an action's setting before the organization decides.
func DefaultSetting(def *ActionDef) Setting {
	return Setting{Action: def.Key, Required: def.DefaultRequired, TwoPerson: def.DefaultTwoPerson,
		Meanings: append([]string(nil), def.Meanings...), TagIDs: []int{}}
}

func (s *Setting) allows(m string) bool {
	if m == "" {
		return false
	}
	for _, x := range s.Meanings {
		if x == m {
			return true
		}
	}
	return false
}

// CoversTag reports whether a tag.write setting covers a tag.
func (s *Setting) CoversTag(tagID int) bool {
	if len(s.TagIDs) == 0 {
		return true
	}
	for _, t := range s.TagIDs {
		if t == tagID {
			return true
		}
	}
	return false
}
