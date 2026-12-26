package tenantbilling

import (
	"fmt"
	"strings"
	"testing"
)

func TestWarningText(t *testing.T) {
	for w, want := range map[string]string{
		fmt.Sprintf("tariff %q ends on %s, before the period: its prices are used for the whole period", "Uffici", "2026-03-31"):                                     "31/03/2026",
		fmt.Sprintf("tariff %q: holiday calendar %d not found, its days are not holidays", "Uffici", 4):                                                              "festività",
		fmt.Sprintf("rule %q: meter %d is not on the site any more", "Parti comuni", 9):                                                                              "Parti comuni",
		fmt.Sprintf("rule %q (%s) uses meter %q of %s", "Parti comuni", "water", "Generale", "electricity"):                                                          `contatore "Generale"`,
		"the tenant's contract covers only part of the period: the shares are not prorated":                                                                          "contratto",
		"no rule allocates anything to this tenant":                                                                                                                  "Nessuna regola",
		fmt.Sprintf("rule %q: the formula is negative in band %s (%.3f): the sub-meters measure more than the main meter; counted as 0", "Parti comuni", "F1", -2.0): "conta zero",
		fmt.Sprintf("no tariff for %s: rule %q not priced", "water", "Acqua"):                                                                                        "manca la tariffa",
		fmt.Sprintf("tariff %q has no price for band %s", "Uffici", "F2"):                                                                                            "fascia F2",
	} {
		if got := WarningText(w, "it"); got == w || !strings.Contains(got, want) {
			t.Errorf("%q in Italian: %q", w, got)
		}
		if got := WarningText(w, "en"); got != w {
			t.Errorf("%q in English: %q", w, got)
		}
	}
	if got := WarningText("something new", "it"); got != "something new" {
		t.Errorf("an unknown warning is changed: %q", got)
	}
}
