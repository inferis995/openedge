// Package pagecursor is the cursor of the lists that grow without end
// (stops, lots, non-conformities, CAPA, labor entries): newest first by a
// time and the id, a page at a time. The cursor is the last row of a page;
// the next page is what comes after it in the same order, read from the
// list's index (WHERE (time, id) < (cursor's time, cursor's id)), however
// deep the page.
//
// The API gives it in the X-Next-Cursor header of a full page and takes it
// back as ?cursor=; the body of a list stays an array.
package pagecursor

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Header is the response header carrying the next page's cursor.
const Header = "X-Next-Cursor"

// TotalHeader carries how many there are when a list is answered a page at a
// time.
const TotalHeader = "X-Total-Count"

// Encode is the cursor after the row of time at and id.
func Encode(at time.Time, id int64) string {
	return fmt.Sprintf("%d.%d", at.UnixMicro(), id)
}

// Decode reads a cursor Encode made; ok false for anything else.
func Decode(s string) (at time.Time, id int64, ok bool) {
	p := strings.Split(strings.TrimSpace(s), ".")
	if len(p) != 2 {
		return time.Time{}, 0, false
	}
	us, err1 := strconv.ParseInt(p[0], 10, 64)
	n, err2 := strconv.ParseInt(p[1], 10, 64)
	if err1 != nil || err2 != nil || n <= 0 {
		return time.Time{}, 0, false
	}
	return time.UnixMicro(us).UTC(), n, true
}
