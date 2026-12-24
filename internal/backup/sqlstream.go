package backup

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// sqlFilter reads the plain SQL of pg_dump once, line by line and with a
// constant amount of memory, and does two things with it:
//
//   - finds out what the file is (Info): which TimescaleDB it was taken with,
//     which tables and how many rows it carries, and whether it is whole;
//   - when it has an output, passes on what must be replayed into a new
//     database: without the DROP/CREATE DATABASE and \connect of the older
//     in-app backups (they would act on the live one), without the owners and
//     the grants of roles this server does not have.
type sqlFilter struct {
	src *bufio.Reader
	dst io.Writer // nil: only look

	// Roles that exist on this server; owner is who owns the restored
	// database.
	roles map[string]bool
	owner string
	// Refuse psql's own commands in the file (when psql cannot do it by
	// itself with \restrict).
	refuseCommands bool

	// OnPhase is called once when the data is over and the indexes begin.
	OnIndexes func()

	info     Info
	preamble bool
	table    string // COPY block being read, empty outside
	rows     int64  // its rows so far
	ownerCol int    // its column that holds a role to rewrite, -1 when none
	blocks   []copied
	tail     []byte
	indexes  bool
}

// copied is a COPY block of the file that was passed on.
type copied struct {
	table string
	rows  int64
}

// Info is what a backup says about itself.
type Info struct {
	Encrypted        bool             `json:"encrypted"`
	TimescaleVersion string           `json:"timescaledb_version,omitempty"`
	HasTimescale     bool             `json:"has_timescaledb"`
	PostgresVersion  string           `json:"postgres_version,omitempty"`
	RawBytes         int64            `json:"raw_bytes"`      // the SQL, uncompressed
	CompressedBytes  int64            `json:"-"`              // of which rows of compressed chunks
	Rows             int64            `json:"rows"`           // in every table
	Hypertables      int64            `json:"hypertables"`    // of the application
	Tables           map[string]int64 `json:"-"`              // rows of the tables of public
	Dropped          int              `json:"dropped_grants"` // grants to roles this server does not have
	DatabaseBytes    int64            `json:"database_bytes"` // of the database it came from, when known
}

// restoredBytes is about how large the restored database will be. The factors
// were measured on real dumps: a row of history is some 50 bytes of text and
// 150 with its indexes, while a compressed chunk is written in hexadecimal,
// twice its size on disk.
func (i *Info) restoredBytes() int64 {
	if i.DatabaseBytes > 0 {
		return i.DatabaseBytes + i.DatabaseBytes/10
	}
	return 3*(i.RawBytes-i.CompressedBytes) + i.CompressedBytes*6/10 + 40<<20
}

const (
	// Before the last comments of a complete dump. A dump that stopped half
	// way (a full disk, a killed container) can be perfectly good gzip; it
	// does not have this line.
	completeMarker = "-- PostgreSQL database dump complete"
	tailBytes      = 512
)

func newSQLFilter(src io.Reader, dst io.Writer) *sqlFilter {
	return &sqlFilter{src: bufio.NewReaderSize(src, 256<<10), dst: dst, preamble: true, ownerCol: -1,
		info: Info{Tables: map[string]int64{}}}
}

// Run reads the file to its end.
func (f *sqlFilter) Run() (*Info, error) {
	first := true
	for {
		line, err := f.src.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			// A line longer than the buffer: a row with a large value. Its
			// beginning says which line it is, the rest is passed on.
			if werr := f.long(line, first); werr != nil {
				return nil, werr
			}
			first = false
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("the file is damaged after %s of data: %w", HumanBytes(uint64(f.info.RawBytes)), err)
		}
		if len(line) > 0 {
			f.count(line)
			var werr error
			if first {
				werr = f.line(line)
			} else {
				werr = f.emit(line)
			}
			if werr != nil {
				return nil, werr
			}
		}
		if err != nil {
			break
		}
		first = true
	}
	if f.table != "" || !bytes.Contains(f.tail, []byte(completeMarker)) {
		return nil, errors.New("the file is incomplete: the dump stops before its end")
	}
	if f.info.HasTimescale && f.info.TimescaleVersion == "" {
		return nil, errors.New("the file does not say which TimescaleDB version it was taken with")
	}
	return &f.info, nil
}

// long handles a piece of a line that does not end in it.
func (f *sqlFilter) long(piece []byte, first bool) error {
	f.count(piece)
	if first && f.table != "" {
		f.row(piece)
	}
	return f.emit(piece)
}

func (f *sqlFilter) count(b []byte) {
	f.info.RawBytes += int64(len(b))
	if f.table != "" && strings.HasPrefix(f.table, "_timescaledb_internal.compress_hyper_") {
		f.info.CompressedBytes += int64(len(b))
	}
	if len(b) >= tailBytes {
		f.tail = append(f.tail[:0], b[len(b)-tailBytes:]...)
		return
	}
	if n := len(f.tail) + len(b) - tailBytes; n > 0 {
		f.tail = append(f.tail[:0], f.tail[n:]...)
	}
	f.tail = append(f.tail, b...)
}

func (f *sqlFilter) emit(b []byte) error {
	if f.dst == nil {
		return nil
	}
	_, err := f.dst.Write(b)
	return err
}

func (f *sqlFilter) row(line []byte) {
	f.rows++
	switch f.table {
	case "_timescaledb_catalog.metadata":
		if v, ok := bytes.CutPrefix(line, []byte("timescaledb_version\t")); ok {
			v, _, _ = bytes.Cut(v, []byte("\t"))
			f.info.TimescaleVersion = string(bytes.TrimSpace(v))
		}
	case "_timescaledb_catalog.hypertable":
		// id, schema, table… The materializations of the continuous
		// aggregates and the compressed twins live in _timescaledb_internal.
		if c := bytes.SplitN(line, []byte("\t"), 3); len(c) == 3 && string(c[1]) == "public" {
			f.info.Hypertables++
		}
	}
}

var (
	copyLine       = regexp.MustCompile(`^COPY ((?:"(?:[^"]|"")+"|[\w$]+)\.(?:"(?:[^"]|"")+"|[\w$]+)) (?:\((.*)\))? ?FROM stdin;\s*$`)
	databaseLine   = regexp.MustCompile(`^(?:DROP|CREATE|ALTER) DATABASE |^COMMENT ON DATABASE |^SECURITY LABEL .*ON DATABASE `)
	statementLine  = regexp.MustCompile(`^(?:CREATE|ALTER|COMMENT|COPY|INSERT|GRANT|REVOKE) `)
	ownerLine      = regexp.MustCompile(`^ALTER .* OWNER TO (?:"(?:[^"]|"")+"|[\w$]+);\s*$`)
	grantLine      = regexp.MustCompile(`^(?:GRANT|REVOKE) .* (?:TO|FROM) ("(?:[^"]|"")+"|[\w$]+)(?: WITH GRANT OPTION)?;\s*$`)
	defaultACLLine = regexp.MustCompile(`^ALTER DEFAULT PRIVILEGES FOR ROLE ("(?:[^"]|"")+"|[\w$]+) .* (?:TO|FROM) ("(?:[^"]|"")+"|[\w$]+)(?: WITH GRANT OPTION)?;\s*$`)
)

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}

func (f *sqlFilter) known(role string) bool {
	role = unquote(role)
	return strings.EqualFold(role, "PUBLIC") || f.roles[role]
}

// line handles one whole line.
//
//nolint:gocyclo // one rule per kind of line
func (f *sqlFilter) line(line []byte) error {
	if f.table != "" {
		if bytes.Equal(bytes.TrimRight(line, "\r\n"), []byte(`\.`)) {
			f.info.Rows += f.rows
			if t, ok := strings.CutPrefix(f.table, "public."); ok {
				f.info.Tables[unquote(t)] = f.rows
			}
			if f.dst != nil {
				f.blocks = append(f.blocks, copied{f.table, f.rows})
			}
			f.table, f.ownerCol, f.rows = "", -1, 0
			return f.emit(line)
		}
		f.row(line)
		if f.ownerCol >= 0 && f.dst != nil {
			return f.emit(f.rewriteOwner(line))
		}
		return f.emit(line)
	}
	switch line[0] {
	case '\n':
		return f.emit(line)
	case '\\':
		// \restrict and \unrestrict fence the file against psql commands
		// hidden in it: the replay puts its own fence around everything.
		// \connect is the older in-app format's, and names the live database.
		w, _, _ := bytes.Cut(bytes.TrimSpace(line), []byte(" "))
		switch string(w) {
		case `\restrict`, `\unrestrict`:
			return nil
		case `\connect`:
			if f.preamble {
				return nil
			}
			return errors.New(`the file asks to connect to another database (\connect): refused`)
		}
		if f.refuseCommands {
			return fmt.Errorf("the file contains a psql command (%s): refused", w)
		}
		return f.emit(line)
	case '-':
		if v, ok := bytes.CutPrefix(line, []byte("-- Dumped from database version ")); ok && f.info.PostgresVersion == "" {
			f.info.PostgresVersion = strings.Fields(string(v) + " ?")[0]
		}
		return f.emit(line)
	}
	if f.preamble {
		if databaseLine.Match(line) {
			return nil
		}
		if statementLine.Match(line) {
			f.preamble = false
		}
	}
	switch line[0] {
	case 'C':
		if m := copyLine.FindSubmatch(line); m != nil {
			f.table = string(m[1])
			// The jobs of the extension belong to a role: the one of the
			// server the backup comes from may not exist here.
			if strings.HasSuffix(f.table, ".bgw_job") {
				for i, c := range strings.Split(string(m[2]), ", ") {
					if c == "owner" {
						f.ownerCol = i
					}
				}
			}
			return f.emit(line)
		}
		if bytes.HasPrefix(line, []byte("COPY ")) {
			// Not something pg_dump writes: its rows would be read as
			// statements, or it reads a file of the server.
			return fmt.Errorf("the file has a COPY that is not of a backup (%.60s): refused", line)
		}
		if bytes.HasPrefix(line, []byte("CREATE EXTENSION IF NOT EXISTS timescaledb ")) {
			f.info.HasTimescale = true
		}
		if !f.indexes && f.info.Rows > 0 && (bytes.HasPrefix(line, []byte("CREATE INDEX ")) || bytes.HasPrefix(line, []byte("CREATE UNIQUE INDEX "))) {
			f.startIndexes()
		}
	case 'A':
		if ownerLine.Match(line) {
			return nil
		}
		if m := defaultACLLine.FindSubmatch(line); m != nil && f.dst != nil && (!f.known(string(m[1])) || !f.known(string(m[2]))) {
			f.info.Dropped++
			return nil
		}
		if !f.indexes && f.info.Rows > 0 && bytes.HasPrefix(line, []byte("ALTER TABLE ONLY ")) {
			f.startIndexes()
		}
	case 'G', 'R':
		if m := grantLine.FindSubmatch(line); m != nil && f.dst != nil && !f.known(string(m[1])) {
			f.info.Dropped++
			return nil
		}
	case 'S':
		// A dump taken by the tools of PostgreSQL 17 sets a parameter a 16
		// server refuses.
		if bytes.HasPrefix(line, []byte("SET transaction_timeout ")) {
			return nil
		}
	}
	return f.emit(line)
}

func (f *sqlFilter) startIndexes() {
	f.indexes = true
	if f.OnIndexes != nil {
		f.OnIndexes()
	}
}

func (f *sqlFilter) rewriteOwner(line []byte) []byte {
	cols := bytes.Split(bytes.TrimRight(line, "\r\n"), []byte("\t"))
	if f.ownerCol >= len(cols) || f.known(string(cols[f.ownerCol])) {
		return line
	}
	cols[f.ownerCol] = []byte(quoteIdent(f.owner))
	return append(bytes.Join(cols, []byte("\t")), '\n')
}

// meter reports how much of a stream has passed, in percent: as a reader
// around it, or as a writer beside it.
type meter struct {
	r     io.Reader
	total int64
	on    func(pct int)
	n     int64
	last  int
}

func (m *meter) add(n int) {
	m.n += int64(n)
	if m.total <= 0 || m.on == nil {
		return
	}
	if pct := int(min(m.n*100/m.total, 100)); pct != m.last {
		m.last = pct
		m.on(pct)
	}
}

func (m *meter) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	m.add(n)
	return n, err
}

func (m *meter) Write(p []byte) (int, error) {
	m.add(len(p))
	return len(p), nil
}
