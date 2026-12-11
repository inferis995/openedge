// Package gs1 builds and reads GS1 identification: GTIN and the other keys
// with their check digit, element strings made of Application Identifiers
// (AI) as they go in a GS1-128 barcode, a GS1 DataMatrix or a GS1 QR, and
// GS1 Digital Link URIs, the web address a QR code carries (docs/modules/GS1.md).
//
// Only the AIs a factory puts on its products, lots and logistic units are
// known (Table); an element string with another AI is refused rather than
// guessed, because without its length the rest of the string cannot be
// split.
package gs1

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// GS is the group separator (ASCII 29): the FNC1 that ends a
// variable-length field in a scanned element string.
const GS = '\x1d'

// AI describes one Application Identifier.
type AI struct {
	Code  string
	Title string // the GS1 data title, as printed on the label
	// Numeric: digits only (else the 82 characters of GS1 set 82).
	Numeric bool
	// Fixed: the value has exactly Max characters; otherwise 1 to Max and
	// an FNC1 follows it unless it is last.
	Fixed bool
	Max   int
	// Check: the last digit is a GS1 check digit (GTIN, SSCC, GLN).
	Check bool
	// Date: YYMMDD.
	Date bool
	// Decimals: the AI is a 4-digit family (310n…) whose last digit is the
	// position of the decimal point.
	Decimals bool
}

// Table holds the AIs this package knows, by code.
var Table = map[string]AI{}

func init() {
	for _, a := range []AI{
		{Code: "00", Title: "SSCC", Numeric: true, Fixed: true, Max: 18, Check: true},
		{Code: "01", Title: "GTIN", Numeric: true, Fixed: true, Max: 14, Check: true},
		{Code: "02", Title: "CONTENT", Numeric: true, Fixed: true, Max: 14, Check: true},
		{Code: "10", Title: "BATCH/LOT", Max: 20},
		{Code: "11", Title: "PROD DATE", Numeric: true, Fixed: true, Max: 6, Date: true},
		{Code: "13", Title: "PACK DATE", Numeric: true, Fixed: true, Max: 6, Date: true},
		{Code: "15", Title: "BEST BEFORE or BEST BY", Numeric: true, Fixed: true, Max: 6, Date: true},
		{Code: "16", Title: "SELL BY", Numeric: true, Fixed: true, Max: 6, Date: true},
		{Code: "17", Title: "USE BY or EXPIRY", Numeric: true, Fixed: true, Max: 6, Date: true},
		{Code: "21", Title: "SERIAL", Max: 20},
		{Code: "22", Title: "CPV", Max: 20},
		{Code: "30", Title: "VAR. COUNT", Numeric: true, Max: 8},
		{Code: "37", Title: "COUNT", Numeric: true, Max: 8},
		{Code: "240", Title: "ADDITIONAL ID", Max: 30},
		{Code: "241", Title: "CUST. PART No.", Max: 30},
		{Code: "400", Title: "ORDER NUMBER", Max: 30},
		{Code: "410", Title: "SHIP TO LOC", Numeric: true, Fixed: true, Max: 13, Check: true},
		{Code: "414", Title: "LOC No.", Numeric: true, Fixed: true, Max: 13, Check: true},
		{Code: "254", Title: "GLN EXTENSION COMPONENT", Max: 20},
		{Code: "7003", Title: "EXPIRY TIME", Numeric: true, Fixed: true, Max: 10},
	} {
		Table[a.Code] = a
	}
	// Net weight and length families: 310n kg, 311n m, 330n kg (logistic).
	for _, f := range []struct{ prefix, title string }{
		{"310", "NET WEIGHT (kg)"}, {"311", "LENGTH (m)"}, {"312", "WIDTH (m)"},
		{"313", "HEIGHT (m)"}, {"315", "NET VOLUME (l)"}, {"316", "NET VOLUME (m3)"},
		{"330", "GROSS WEIGHT (kg)"},
	} {
		for d := 0; d <= 5; d++ {
			code := fmt.Sprintf("%s%d", f.prefix, d)
			Table[code] = AI{Code: code, Title: f.title, Numeric: true, Fixed: true, Max: 6, Decimals: true}
		}
	}
}

// predefined are the first two digits of the AIs whose length is fixed by
// the GS1 General Specifications: no FNC1 follows them even when they are
// not last (figure 7.8.5-2). An AI is fixed only if it is in this list.
var predefined = map[string]int{
	"00": 20, "01": 16, "02": 16, "03": 16, "04": 18, "11": 8, "12": 8, "13": 8,
	"14": 8, "15": 8, "16": 8, "17": 8, "18": 8, "19": 8, "20": 4, "31": 10,
	"32": 10, "33": 10, "34": 10, "35": 10, "36": 10, "41": 16,
}

// needsSeparator: whether a field of this AI that is not last must be
// followed by FNC1.
func needsSeparator(ai string) bool {
	_, ok := predefined[ai[:2]]
	return !ok
}

// CheckDigit computes the GS1 mod-10 check digit of the digits given
// (without the check digit).
func CheckDigit(digits string) (int, error) {
	sum := 0
	for i := len(digits) - 1; i >= 0; i-- {
		c := digits[i]
		if c < '0' || c > '9' {
			return 0, errors.New("digits only")
		}
		d := int(c - '0')
		// From the right, the first digit before the check digit weighs 3.
		if (len(digits)-1-i)%2 == 0 {
			d *= 3
		}
		sum += d
	}
	return (10 - sum%10) % 10, nil
}

// validKey: digits, of length n, with a correct check digit.
func validKey(s string, n int) error {
	if len(s) != n {
		return fmt.Errorf("%d digits expected, %d given", n, len(s))
	}
	want, err := CheckDigit(s[:n-1])
	if err != nil {
		return err
	}
	if int(s[n-1]-'0') != want {
		return fmt.Errorf("wrong check digit: %c given, %d expected", s[n-1], want)
	}
	return nil
}

// NormalizeGTIN checks a GTIN-8, -12 (UPC), -13 (EAN) or -14 and returns
// it on 14 digits (with leading zeros), as it goes in AI (01). Spaces and
// dashes are ignored.
func NormalizeGTIN(s string) (string, error) {
	s = strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(s))
	switch len(s) {
	case 8, 12, 13, 14:
	default:
		return "", fmt.Errorf("GTIN: 8, 12, 13 or 14 digits, %d given", len(s))
	}
	if err := validKey(s, len(s)); err != nil {
		return "", fmt.Errorf("GTIN: %v", err)
	}
	return strings.Repeat("0", 14-len(s)) + s, nil
}

// CompleteGTIN appends the check digit to 7, 11, 12 or 13 digits.
func CompleteGTIN(s string) (string, error) {
	switch len(s) {
	case 7, 11, 12, 13:
	default:
		return "", errors.New("GTIN without check digit: 7, 11, 12 or 13 digits")
	}
	d, err := CheckDigit(s)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%d", s, d), nil
}

// ValidCompanyPrefix: a GS1 Company Prefix is 4 to 12 digits.
func ValidCompanyPrefix(s string) error {
	if len(s) < 4 || len(s) > 12 {
		return errors.New("GS1 company prefix: 4 to 12 digits")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return errors.New("GS1 company prefix: digits only")
		}
	}
	return nil
}

// SSCC builds the 18-digit Serial Shipping Container Code from an
// extension digit, the company prefix and a serial reference.
func SSCC(extension int, prefix string, serial int64) (string, error) {
	if extension < 0 || extension > 9 {
		return "", errors.New("SSCC: extension digit 0 to 9")
	}
	if err := ValidCompanyPrefix(prefix); err != nil {
		return "", err
	}
	width := 16 - len(prefix)
	ref := fmt.Sprintf("%0*d", width, serial)
	if serial < 0 || len(ref) > width {
		return "", fmt.Errorf("SSCC: the serial reference has %d digits with this prefix", width)
	}
	body := fmt.Sprintf("%d%s%s", extension, prefix, ref)
	d, _ := CheckDigit(body)
	return fmt.Sprintf("%s%d", body, d), nil
}

// cset82 is GS1 AI encodable character set 82.
const cset82 = `!"%&'()*+,-./0123456789:;<=>?ABCDEFGHIJKLMNOPQRSTUVWXYZ_abcdefghijklmnopqrstuvwxyz`

// Element is one AI with its value.
type Element struct {
	AI    string `json:"ai"`
	Title string `json:"title"`
	Value string `json:"value"`
	// Date is the value of a date AI as YYYY-MM-DD (a day 00 is the last
	// day of the month).
	Date string `json:"date,omitempty"`
}

// Validate checks an element's value against its AI.
func (e *Element) Validate() error {
	a, ok := Table[e.AI]
	if !ok {
		return fmt.Errorf("AI (%s) is not supported", e.AI)
	}
	e.Title = a.Title
	v := e.Value
	switch {
	case v == "":
		return fmt.Errorf("(%s): empty", e.AI)
	case a.Fixed && len(v) != a.Max:
		return fmt.Errorf("(%s) %s: %d characters expected, %d given", e.AI, a.Title, a.Max, len(v))
	case len(v) > a.Max:
		return fmt.Errorf("(%s) %s: at most %d characters, %d given", e.AI, a.Title, a.Max, len(v))
	}
	for _, r := range v {
		if a.Numeric && (r < '0' || r > '9') {
			return fmt.Errorf("(%s) %s: digits only", e.AI, a.Title)
		}
		if !strings.ContainsRune(cset82, r) {
			return fmt.Errorf("(%s) %s: %q is not in the GS1 character set", e.AI, a.Title, r)
		}
	}
	if a.Check {
		if err := validKey(v, a.Max); err != nil {
			return fmt.Errorf("(%s) %s: %v", e.AI, a.Title, err)
		}
	}
	if a.Date {
		d, err := ParseDate(v, time.Now())
		if err != nil {
			return fmt.Errorf("(%s) %s: %v", e.AI, a.Title, err)
		}
		e.Date = d.Format("2006-01-02")
	}
	return nil
}

// ParseDate reads YYMMDD with the GS1 century rule: the year is the one
// within 49 years in the past and 50 in the future of now (General
// Specifications 7.12). Day 00 is the last day of the month.
func ParseDate(v string, now time.Time) (time.Time, error) {
	if len(v) != 6 {
		return time.Time{}, errors.New("date: YYMMDD")
	}
	var yy, mm, dd int
	if _, err := fmt.Sscanf(v, "%2d%2d%2d", &yy, &mm, &dd); err != nil {
		return time.Time{}, errors.New("date: YYMMDD")
	}
	if mm < 1 || mm > 12 {
		return time.Time{}, errors.New("date: month 01 to 12")
	}
	cur := now.Year()
	year := cur/100*100 + yy
	switch diff := year - cur; {
	case diff > 50:
		year -= 100
	case diff < -49:
		year += 100
	}
	last := time.Date(year, time.Month(mm)+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if dd == 0 {
		dd = last
	}
	if dd > last {
		return time.Time{}, errors.New("date: no such day")
	}
	return time.Date(year, time.Month(mm), dd, 0, 0, 0, 0, time.UTC), nil
}

// FormatDate writes a date as YYMMDD.
func FormatDate(t time.Time) string { return t.Format("060102") }

// sorted puts the fixed-length fields first, so that only the variable
// ones may need a separator and the last of them none (the order GS1
// recommends to make the symbol shortest). The relative order is kept.
func sorted(els []Element) []Element {
	out := make([]Element, 0, len(els))
	for _, e := range els {
		if !needsSeparator(e.AI) {
			out = append(out, e)
		}
	}
	for _, e := range els {
		if needsSeparator(e.AI) {
			out = append(out, e)
		}
	}
	return out
}

// Check validates every element and that no AI is repeated.
func Check(els []Element) error {
	if len(els) == 0 {
		return errors.New("no element")
	}
	seen := map[string]bool{}
	for i := range els {
		if err := els[i].Validate(); err != nil {
			return err
		}
		if seen[els[i].AI] {
			return fmt.Errorf("AI (%s) appears twice", els[i].AI)
		}
		seen[els[i].AI] = true
	}
	return nil
}

// HRI is the human readable interpretation printed under a barcode:
// "(01)08012345678906(17)271231(10)L-42".
func HRI(els []Element) string {
	var b strings.Builder
	for _, e := range sorted(els) {
		b.WriteString("(" + e.AI + ")" + e.Value)
	}
	return b.String()
}

// ElementString is the data of a GS1-128, GS1 DataMatrix or GS1 QR
// symbol without the leading FNC1: the fields one after the other, sep
// after each variable-length field that is not last. For a symbol pass the
// encoder's FNC1; for what a scanner transmits pass GS.
func ElementString(els []Element, sep rune) string {
	var b strings.Builder
	s := sorted(els)
	for i, e := range s {
		b.WriteString(e.AI + e.Value)
		if i < len(s)-1 && needsSeparator(e.AI) {
			b.WriteRune(sep)
		}
	}
	return b.String()
}
