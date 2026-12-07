package esign

import (
	"errors"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/auth"
)

// The signing flow, step by step: whoever is not a person in a session,
// a shared account, a meaning the action does not allow, the author of
// the record under the two-person rule, a failed re-authentication: each
// stops it where it should, and re-authentication is asked only last.
func TestEvaluateFlow(t *testing.T) {
	approve := Setting{Action: ActionRecordApprove, Required: true, TwoPerson: true, Meanings: []string{MeaningApproved, MeaningReviewed}}
	base := func() *Attempt {
		return &Attempt{Setting: approve, SignerID: 2, AuthorID: 1, Meaning: MeaningApproved, Interactive: true, ForbidShared: true}
	}
	ok := func() error { return nil }
	cases := []struct {
		name   string
		mod    func(*Attempt)
		reauth func() error
		step   Step
		code   string
		status int
	}{
		{"signed", func(*Attempt) {}, ok, StepSigned, "", 0},
		{"the MCP server, an API key, a delegated token", func(a *Attempt) { a.Interactive = false }, ok, StepInteractive, CodeNotInteractive, 403},
		{"a shared account", func(a *Attempt) { a.SharedAccount = true }, ok, StepAccount, CodeSharedAccount, 403},
		{"a shared account where the policy allows it", func(a *Attempt) { a.SharedAccount, a.ForbidShared = true, false }, ok, StepSigned, "", 0},
		{"no meaning", func(a *Attempt) { a.Meaning = "" }, ok, StepMeaning, CodeMeaning, 400},
		{"a meaning the action does not allow", func(a *Attempt) { a.Meaning = MeaningPerformed }, ok, StepMeaning, CodeMeaning, 400},
		{"an unknown meaning", func(a *Attempt) { a.Meaning = "whatever" }, ok, StepMeaning, CodeMeaning, 400},
		{"the author approving their own record", func(a *Attempt) { a.SignerID = 1 }, ok, StepTwoPerson, CodeTwoPerson, 403},
		{"the author, without the two-person rule", func(a *Attempt) { a.SignerID, a.Setting.TwoPerson = 1, false }, ok, StepSigned, "", 0},
		{"a record with no known author", func(a *Attempt) { a.SignerID, a.AuthorID = 1, 0 }, ok, StepSigned, "", 0},
		{"a wrong password", func(*Attempt) {}, func() error { return auth.ErrReauthPassword }, StepReauth, CodeReauth, 403},
		{"a wrong MFA code", func(*Attempt) {}, func() error { return auth.ErrReauthMFA }, StepReauth, CodeReauth, 403},
		{"the MFA code missing", func(*Attempt) {}, func() error { return auth.ErrReauthMFARequired }, StepReauth, CodeMFARequired, 403},
		{"a locked account", func(*Attempt) {}, func() error { return auth.ErrReauthLocked }, StepReauth, CodeLocked, 403},
		{"the database failing", func(*Attempt) {}, func() error { return errors.New("down") }, StepReauth, CodeReauth, 500},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := base()
			c.mod(a)
			asked := false
			step, r := Evaluate(a, func() error { asked = true; return c.reauth() })
			if step != c.step {
				t.Fatalf("step %s, want %s", step, c.step)
			}
			if c.code == "" {
				if r != nil {
					t.Fatalf("refused: %+v", r)
				}
				return
			}
			if r == nil || r.Code != c.code || r.Status != c.status {
				t.Fatalf("refusal %+v, want %s/%d", r, c.code, c.status)
			}
			// The password is asked only once everything else passed: a
			// refused signature never spends the lockout budget.
			if asked != (c.step == StepReauth) {
				t.Fatalf("re-authentication asked=%v at step %s", asked, step)
			}
		})
	}
}

func TestRecordHashIsStable(t *testing.T) {
	a := RecordHash(map[string]interface{}{"b": 2, "a": []int{1, 2}, "c": "x"})
	b := RecordHash(map[string]interface{}{"c": "x", "a": []int{1, 2}, "b": 2})
	if a != b || len(a) != 64 {
		t.Fatalf("%s %s", a, b)
	}
	if RecordHash(RecipeContent{ID: 1, Values: []RecipeValue{{1, "5"}}}) == RecordHash(RecipeContent{ID: 1, Values: []RecipeValue{{1, "6"}}}) {
		t.Fatal("a changed value must change the hash")
	}
}

func TestPasswordPolicy(t *testing.T) {
	p := Policy{MinPasswordLength: 14, PasswordClasses: 3}
	for pw, ok := range map[string]bool{
		"short-Pass-1":         false, // 12 characters
		"alllowercaseletters":  false, // one class
		"lowercase-and-dashes": false, // two classes
		"Lowercase-and-UPPER":  true,  // three
		"àèìòù-ÀÈÌÒÙ-èèè":      true,  // accented letters are letters
	} {
		if err := CheckPassword(&p, pw); (err == nil) != ok {
			t.Errorf("%q: %v", pw, err)
		}
	}
	bad := DefaultPolicy()
	bad.MinPasswordLength = 8
	if bad.Validate() == nil {
		t.Error("a policy below the product's minimum")
	}
}

func TestSessionVerdict(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	p := Policy{SessionIdleMinutes: 15, ReauthIntervalMinutes: 480}
	cases := []struct {
		name         string
		issued, last time.Time
		want         string
	}{
		{"fresh", now.Add(-time.Hour), now.Add(-time.Minute), ""},
		{"first request of a session", now.Add(-time.Hour), time.Time{}, ""},
		{"idle", now.Add(-time.Hour), now.Add(-16 * time.Minute), SessionIdle},
		{"too old", now.Add(-9 * time.Hour), now.Add(-time.Minute), SessionReauth},
	}
	for _, c := range cases {
		if got := SessionVerdict(&p, c.issued, c.last, now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if SessionVerdict(&Policy{}, now.Add(-100*time.Hour), now.Add(-100*time.Hour), now) != "" {
		t.Error("a policy without timeouts ends no session")
	}
}

func TestSettingDefaults(t *testing.T) {
	for i := range Actions {
		a := &Actions[i]
		st := DefaultSetting(a)
		if len(st.Meanings) == 0 {
			t.Errorf("%s offers no meaning", a.Key)
		}
		for _, m := range st.Meanings {
			if !ValidMeaning(m) {
				t.Errorf("%s: unknown meaning %s", a.Key, m)
			}
		}
	}
	tw := Setting{TagIDs: []int{3, 4}}
	if !tw.CoversTag(4) || tw.CoversTag(5) || !(&Setting{}).CoversTag(9) {
		t.Error("tag scope")
	}
}
