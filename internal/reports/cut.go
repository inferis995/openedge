package reports

import "strings"

// WrappedCell is how much text fits in the six lines of a row of a Wrap
// table, with room to spare.
const WrappedCell = 200

// CutParts cuts a text in parts of at most n characters, at the end of a line
// when it can and of a word otherwise: one row each, so that a long text is
// printed whole.
func CutParts(s string, n int) []string {
	var out []string
	cur := ""
	for _, line := range strings.Split(s, "\n") {
		for len([]rune(line)) > n {
			r := []rune(line)
			at := strings.LastIndex(string(r[:n]), " ")
			if at <= 0 {
				at = len(string(r[:n]))
			}
			if cur != "" {
				out, cur = append(out, cur), ""
			}
			out, line = append(out, line[:at]), strings.TrimSpace(line[at:])
		}
		// Every line of its own takes at least one line of the row.
		if cur != "" && (len([]rune(cur))+len([]rune(line)) > n || strings.Count(cur, "\n") >= 3) {
			out, cur = append(out, cur), ""
		}
		if cur != "" {
			cur += "\n"
		}
		cur += line
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
