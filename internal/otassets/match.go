package otassets

import (
	"regexp"
	"strings"
	"unicode"
)

// Matching an advisory's products to the inventory (docs/modules/OT_ASSETS.md,
// "Matching"). It is deliberately conservative: a vulnerability is only
// suggested for an asset whose vendor is the product's, whose product
// identity agrees (order number, CPE, model or family), and whose firmware
// is in the affected range — or unknown, which lowers the confidence. A
// firmware outside the range, or in the range of a product listed as fixed,
// is no match. Every suggestion carries its reasons and waits for a person
// to confirm or dismiss it.

// MatchThreshold is the confidence under which nothing is suggested.
const MatchThreshold = 40

// Reason is why (or how far) an asset matched a product.
type Reason struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
	Points int    `json:"points"`
}

// Match is an asset matched to a product of an advisory.
type Match struct {
	ProductID  string   `json:"product_id"`
	Confidence int      `json:"confidence"`
	Reasons    []Reason `json:"reasons"`
}

var vendorAliases = map[string]string{
	"allen bradley": "rockwell", "allenbradley": "rockwell", "rockwell automation": "rockwell", "rockwell": "rockwell",
	"schneider electric": "schneider", "schneider": "schneider", "telemecanique": "schneider", "modicon": "schneider",
	"general electric": "ge", "ge digital": "ge", "ge vernova": "ge", "emerson process management": "emerson",
	"mitsubishi electric": "mitsubishi", "phoenix contact": "phoenixcontact", "phoenixcontact": "phoenixcontact",
	"wago kontakttechnik": "wago", "hirschmann automation and control": "hirschmann", "b r industrial automation": "b&r",
	"b&r industrial automation": "b&r", "br automation": "b&r", "beckhoff automation": "beckhoff", "3s smart software solutions": "codesys",
	"codesys group": "codesys", "honeywell international": "honeywell", "yokogawa electric": "yokogawa", "omron corporation": "omron",
	"siemens productcert": "siemens", "siemens energy": "siemens", "moxa inc": "moxa", "hitachi energy": "hitachi energy",
}

var vendorSuffixes = map[string]bool{"ag": true, "gmbh": true, "inc": true, "corp": true, "corporation": true, "co": true, "ltd": true,
	"llc": true, "se": true, "sa": true, "spa": true, "srl": true, "kg": true, "plc": true, "limited": true, "group": false, "bv": true,
	"nv": true, "oy": true, "ab": true, "as": true, "kk": true, "productcert": true, "psirt": true, "cert": true}

// normVendor writes a vendor's name the way two advisories and an
// inventory agree on: lower case, no punctuation, no company suffix, the
// usual aliases (Allen-Bradley is Rockwell).
func normVendor(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '&' {
			return r
		}
		return ' '
	}, s)
	words := strings.Fields(s)
	for len(words) > 1 && vendorSuffixes[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	s = strings.Join(words, " ")
	if a, ok := vendorAliases[s]; ok {
		return a
	}
	for k, v := range vendorAliases {
		if strings.HasPrefix(s, k+" ") {
			return v
		}
	}
	return s
}

// compact keeps letters and digits only, lower case: "S7-1500" and
// "s7 1500" are both "s71500".
func compact(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// orderPattern matches an order number against a pattern of the advisory
// ("6ES7513-1AL0*-0AB0", "6GK5 2xx-xxxxx-xxxx"): x and * stand for any
// characters, spaces and dashes are ignored.
func orderPattern(pattern, order string) bool {
	p, o := strings.ToLower(pattern), compact(order)
	if p == "" || o == "" {
		return false
	}
	var re strings.Builder
	re.WriteString("^")
	for _, r := range p {
		switch {
		case r == '*':
			re.WriteString(".*")
		case r == 'x' || r == '?':
			re.WriteString(".")
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			re.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	re.WriteString("$")
	m, err := regexp.MatchString(re.String(), o)
	return err == nil && m
}

func tokens(s string) map[string]bool {
	out := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' }) {
		f = strings.Trim(f, "-")
		if len(f) >= 2 {
			out[f] = true
		}
	}
	return out
}

// generic words that say nothing of a product.
var genericTokens = map[string]bool{"cpu": true, "family": true, "series": true, "module": true, "firmware": true, "all": true,
	"versions": true, "version": true, "and": true, "the": true, "for": true, "device": true, "devices": true, "products": true}

// MatchProduct scores an asset against one product of an advisory
// (publisher names the vendor when the product tree does not). ok is false
// when the asset is not the product, or not an affected version of it.
//
//nolint:gocyclo // one rule after the other
func MatchProduct(a *Asset, p *Product, publisher string) (Match, bool) {
	m := Match{ProductID: p.ID}
	av := normVendor(a.Vendor)
	pv := normVendor(p.Vendor)
	if pv == "" {
		pv = normVendor(publisher)
	}
	var cpe *CPE
	if a.CPE != "" {
		cpe = ParseCPE(a.CPE)
	}
	pcpe := ParseCPE(p.CPE)
	if av == "" && cpe != nil {
		av = normVendor(cpe.Vendor)
	}
	if av == "" || pv == "" || (av != pv && !strings.HasPrefix(av, pv+" ") && !strings.HasPrefix(pv, av+" ")) {
		return m, false
	}
	m.Reasons = append(m.Reasons, Reason{Code: "vendor", Detail: p.Vendor, Points: 10})
	// The product.
	best := Reason{}
	pick := func(r Reason) {
		if r.Points > best.Points {
			best = r
		}
	}
	if cpe != nil && pcpe != nil && cpe.Product != "" && compact(cpe.Product) == compact(pcpe.Product) {
		pick(Reason{Code: "cpe", Detail: p.CPE, Points: 70})
	}
	if a.OrderNumber != "" {
		for _, pat := range append(append([]string{}, p.Models...), p.SKUs...) {
			if orderPattern(pat, a.OrderNumber) {
				pick(Reason{Code: "order_number", Detail: pat, Points: 60})
				break
			}
		}
	}
	prod := compact(p.Product)
	family := compact(p.Family)
	for _, field := range []string{a.Model, a.ProductFamily, a.OrderNumber} {
		c := compact(field)
		if c == "" {
			continue
		}
		switch {
		case c == prod && prod != "":
			pick(Reason{Code: "model_exact", Detail: p.Product, Points: 50})
		case len(c) >= 4 && prod != "" && (strings.Contains(prod, c) || strings.Contains(c, prod) && len(prod) >= 4):
			pick(Reason{Code: "model_contains", Detail: p.Product, Points: 35})
		case len(c) >= 4 && family != "" && len(family) >= 4 && (strings.Contains(c, family) || strings.Contains(family, c)):
			pick(Reason{Code: "family", Detail: p.Family, Points: 25})
		}
	}
	if best.Points == 0 {
		at := tokens(a.Model + " " + a.ProductFamily)
		pt := tokens(p.Product + " " + p.Family)
		inter, union := 0, 0
		seen := map[string]bool{}
		for t := range at {
			if genericTokens[t] {
				continue
			}
			seen[t] = true
			union++
			if pt[t] {
				inter++
			}
		}
		for t := range pt {
			if !genericTokens[t] && !seen[t] {
				union++
			}
		}
		if union > 0 && inter >= 1 && float64(inter)/float64(union) >= 0.5 {
			pick(Reason{Code: "model_tokens", Detail: p.Product, Points: 20})
		}
	}
	if best.Points == 0 {
		return m, false
	}
	m.Reasons = append(m.Reasons, best)
	// The version.
	fw := a.FirmwareVersion
	if fw == "" && cpe != nil {
		fw = cpe.Version
	}
	switch {
	case p.Range != nil:
		if fw == "" {
			m.Reasons = append(m.Reasons, Reason{Code: "version_unknown", Detail: p.Range.Text})
			break
		}
		in, ok := p.Range.Contains(fw)
		switch {
		case !ok:
			m.Reasons = append(m.Reasons, Reason{Code: "version_not_comparable", Detail: fw + " / " + p.Range.Text})
		case !in:
			return m, false
		case p.Range.All:
			m.Reasons = append(m.Reasons, Reason{Code: "all_versions", Detail: p.Range.Text, Points: 20})
		default:
			m.Reasons = append(m.Reasons, Reason{Code: "version_in_range", Detail: fw + " ∈ " + p.Range.Text, Points: 30})
		}
	case p.Version != "":
		if fw == "" {
			m.Reasons = append(m.Reasons, Reason{Code: "version_unknown", Detail: p.Version})
			break
		}
		cmp, ok := CompareVersions(fw, p.Version)
		switch {
		case !ok:
			m.Reasons = append(m.Reasons, Reason{Code: "version_not_comparable", Detail: fw + " / " + p.Version})
		case cmp != 0:
			return m, false
		default:
			m.Reasons = append(m.Reasons, Reason{Code: "version_equal", Detail: p.Version, Points: 30})
		}
	default:
		m.Reasons = append(m.Reasons, Reason{Code: "all_versions", Points: 15})
	}
	for _, r := range m.Reasons {
		m.Confidence += r.Points
	}
	if m.Confidence > 100 {
		m.Confidence = 100
	}
	return m, m.Confidence >= MatchThreshold
}

// MatchVulnerability finds the best affected product of a vulnerability for
// an asset. A product listed as fixed that the asset is (same identity, a
// version in its range or equal) wins over an affected one: the asset has
// the fix.
func MatchVulnerability(a *Asset, adv *Advisory, v *Vulnerability) (Match, bool) {
	if a.Lifecycle == Decommissioned {
		return Match{}, false
	}
	for _, id := range v.Fixed {
		p := adv.Product(id)
		if p == nil || (p.Range == nil && p.Version == "") {
			continue
		}
		if m, ok := MatchProduct(a, p, adv.Publisher); ok && hasReason(m, "version_in_range", "version_equal") {
			return Match{}, false
		}
	}
	var best Match
	found := false
	for _, id := range v.Affected {
		p := adv.Product(id)
		if p == nil {
			continue
		}
		if m, ok := MatchProduct(a, p, adv.Publisher); ok && m.Confidence > best.Confidence {
			best, found = m, true
		}
	}
	return best, found
}

func hasReason(m Match, codes ...string) bool {
	for _, r := range m.Reasons {
		for _, c := range codes {
			if r.Code == c {
				return true
			}
		}
	}
	return false
}
