package models

import "database/sql"

// DriverTagColumns is what a driver needs to know about a tag in order to
// read it and publish it, as a SELECT list: all of it. A driver that chose
// its columns got whichever existed the day it was written, and read the
// others as their zero values: no conversion, no fault limits.
var DriverTagColumns = TagColumns("")

// ScanDriverTag reads one row selected with DriverTagColumns.
func ScanDriverTag(rows *sql.Rows, t *Tag, extra ...interface{}) error {
	return ScanTag(rows, t, extra...)
}
