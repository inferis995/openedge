package tagsheet

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// numbersExact is the "language" of a number a workbook holds as a number.
const numbersExact = "exact"

// grouped is a whole number written with a separator every three digits.
var grouped = regexp.MustCompile(`^[+-]?[1-9]\d{0,2}([.,'])\d{3}`)

// spaces are the ones a spreadsheet writes between the thousands.
var spaces = strings.NewReplacer("\u00a0", " ", "\u202f", " ")

// parseNumber reads a number as people write it: "0,5" or "0.5", "1.234,5" or
// "1,234.5". lang is the language of the sheet, "" when it is not known: an
// Italian "27.648" is twenty-seven thousand and an English one is not, and a
// number that could be either is refused rather than read a thousand times
// too small.
//
//nolint:gocyclo // one way to write a number after the other
func parseNumber(v, lang string) (n float64, code string) {
	v = strings.TrimSpace(spaces.Replace(v))
	if strings.Contains(v, " ") {
		// Inside a number a space separates the thousands, and nothing else.
		parts := strings.Split(v, " ")
		last := parts[len(parts)-1]
		if i := strings.IndexAny(last, ".,"); i >= 0 {
			last = last[:i]
		}
		if !groups(append(parts[:len(parts)-1:len(parts)-1], last), len(parts)-1) {
			return 0, CodeBadNumber
		}
		v = strings.ReplaceAll(v, " ", "")
	}
	if lang != numbersExact {
		dot, comma := strings.Count(v, "."), strings.Count(v, ",")
		switch {
		case dot > 0 && comma > 0:
			// Both: the last one is the decimal separator.
			thousands := ","
			if strings.LastIndex(v, ",") > strings.LastIndex(v, ".") {
				thousands = "."
			}
			if !groups(strings.FieldsFunc(v, func(r rune) bool { return string(r) == "." || string(r) == "," }), strings.Count(v, thousands)) {
				return 0, CodeBadNumber
			}
			v = strings.ReplaceAll(v, thousands, "")
		case dot > 1 || comma > 1:
			// More than once: it separates the thousands.
			if !groups(strings.FieldsFunc(v, func(r rune) bool { return r == '.' || r == ',' }), dot+comma) {
				return 0, CodeBadNumber
			}
			v = strings.NewReplacer(".", "", ",", "").Replace(v)
		case dot+comma == 1:
			if len(v)-strings.IndexAny(v, ".,") == 4 && grouped.MatchString(v) &&
				(lang != "it" || comma != 1) && (lang != "en" || dot != 1) {
				return 0, CodeAmbiguousNumber
			}
		}
		v = strings.ReplaceAll(v, ",", ".")
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, CodeBadNumber
	}
	return n, ""
}

// groups says whether the first n separators of a number leave groups of
// three digits behind them.
func groups(parts []string, n int) bool {
	if len(parts) <= n || strings.TrimLeft(parts[0], "+-") == "" || len(strings.TrimLeft(parts[0], "+-")) > 3 {
		return false
	}
	for _, p := range parts[1 : n+1] {
		if len(p) != 3 {
			return false
		}
	}
	return true
}

// ParseNumber reads a number from a file whose language is not known; one
// that could be read two ways is taken with a decimal separator.
func ParseNumber(v string) (float64, bool) {
	n, code := parseNumber(v, "")
	if code == CodeAmbiguousNumber {
		n, code = parseNumber(strings.ReplaceAll(v, ",", "."), "en")
	}
	return n, code == ""
}

// writeNumber writes a number as the language does.
func writeNumber(n float64, lang string) string {
	s := strconv.FormatFloat(n, 'f', -1, 64)
	if lang == "it" {
		return strings.ReplaceAll(s, ".", ",")
	}
	return s
}
