package tenantbilling

import "regexp"

// The warnings of a statement are stored in English, whoever reads it; the
// document says them in its own language. The web page has the same list
// (services/web-ui/src/lib/tenantBilling.ts).
var warningsIt = []struct {
	re *regexp.Regexp
	it string
}{
	{regexp.MustCompile(`^tariff "(.*)" ends on (\d{4})-(\d\d)-(\d\d), before the period: .*$`),
		`La tariffa "$1" finisce il $4/$3/$2, prima del periodo: i suoi prezzi valgono per tutto il periodo.`},
	{regexp.MustCompile(`^tariff "(.*)": holiday calendar \d+ not found, .*$`),
		`Tariffa "$1": il calendario delle festività non c'è più, i suoi giorni non contano come festivi.`},
	{regexp.MustCompile(`^rule "(.*)": meter \d+ is not on the site any more$`),
		`Regola "$1": un suo contatore non è più nel sito.`},
	{regexp.MustCompile(`^rule "(.*)" \(\w+\) uses meter "(.*)" of \w+$`),
		`La regola "$1" usa il contatore "$2", che misura un altro servizio.`},
	{regexp.MustCompile(`^the tenant's contract covers only part of the period: .*$`),
		`Il contratto copre solo una parte del periodo: le quote non sono riproporzionate.`},
	{regexp.MustCompile(`^no rule allocates anything to this tenant$`),
		`Nessuna regola assegna consumi a questo inquilino.`},
}

// WarningText is a warning in the reader's language; one that is not known
// is given as it is.
func WarningText(w, lang string) string {
	if lang == "en" {
		return w
	}
	for i := range warningsIt {
		if warningsIt[i].re.MatchString(w) {
			return warningsIt[i].re.ReplaceAllString(w, warningsIt[i].it)
		}
	}
	return w
}
