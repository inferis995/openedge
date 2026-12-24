package backup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

const dumpHead = `--
-- PostgreSQL database dump
--

\restrict abc

-- Dumped from database version 16.16
-- Dumped by pg_dump version 16.16

SET statement_timeout = 0;
SET transaction_timeout = 0;
`

const dumpTables = `COPY public.organizations (id, name) FROM stdin;
1	A
\.

COPY public.users (id, username) FROM stdin;
1	admin
2	DROP DATABASE industrial_edge;
\.

COPY public.gateways (id) FROM stdin;
\.
COPY public.tags (id) FROM stdin;
\.
COPY public.global_settings (key, value) FROM stdin;
a	b
\.
`

const dumpTail = `--
-- PostgreSQL database dump complete
--

\unrestrict abc
`

func filter(t *testing.T, in string, set func(*sqlFilter)) (string, *Info, error) {
	t.Helper()
	var out bytes.Buffer
	f := newSQLFilter(strings.NewReader(in), &out)
	f.roles, f.owner = map[string]bool{"plant": true}, "plant"
	if set != nil {
		set(f)
	}
	info, err := f.Run()
	return out.String(), info, err
}

// The dumps inside the zips of the earlier releases begin by dropping the
// database they are of, and connect to it by name.
func TestFilterMakesAnOldDumpHarmless(t *testing.T) {
	in := dumpHead + `DROP DATABASE IF EXISTS industrial_edge;
CREATE DATABASE industrial_edge WITH TEMPLATE = template0 ENCODING = 'UTF8' LOCALE_PROVIDER = libc LOCALE = 'en_US.utf8';


ALTER DATABASE industrial_edge OWNER TO someone;

\unrestrict abc
\connect industrial_edge
\restrict abc

SET statement_timeout = 0;

ALTER DATABASE industrial_edge SET timescaledb.x TO 'y';

CREATE EXTENSION IF NOT EXISTS timescaledb WITH SCHEMA public;
CREATE TABLE public.users (id integer);
ALTER TABLE public.users OWNER TO someone;
COPY _timescaledb_catalog.metadata (key, value, include_in_telemetry) FROM stdin;
timescaledb_version	2.19.3	f
\.
COPY _timescaledb_catalog.hypertable (id, schema_name, table_name) FROM stdin;
1	public	tag_history
2	_timescaledb_internal	_compressed_hypertable_2
\.
COPY _timescaledb_config.bgw_job (id, owner, proc_name) FROM stdin;
1000	someone	policy_retention
1001	plant	policy_compression
\.
COPY _timescaledb_internal._compressed_hypertable_2  FROM stdin;
\.
` + dumpTables + `GRANT SELECT ON TABLE public.users TO grafana;
GRANT SELECT ON TABLE public.users TO PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE someone IN SCHEMA public GRANT SELECT ON TABLES TO grafana;
` + dumpTail
	out, info, err := filter(t, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	sql := strings.Replace(out, "2\tDROP DATABASE industrial_edge;\n", "", 1) // a user's name: data
	if sql == out {
		t.Error("a row was taken for a statement")
	}
	for _, bad := range []string{"DATABASE industrial_edge", `\connect`, `\restrict`, `\unrestrict`, "OWNER TO", "transaction_timeout", "grafana", "someone"} {
		if strings.Contains(sql, bad) {
			t.Errorf("%q is still there:\n%s", bad, sql)
		}
	}
	for _, good := range []string{"1000\t\"plant\"\tpolicy_retention", "1001\tplant\t", "TO PUBLIC", "CREATE EXTENSION", "SET statement_timeout"} {
		if !strings.Contains(sql, good) {
			t.Errorf("%q is missing", good)
		}
	}
	if info.TimescaleVersion != "2.19.3" || !info.HasTimescale || info.Hypertables != 1 || info.Tables["users"] != 2 || info.PostgresVersion != "16.16" {
		t.Errorf("%+v", info)
	}
	if info.Dropped != 2 {
		t.Errorf("%d permissions left out, want 2", info.Dropped)
	}
}

func TestFilterRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		in, want string
		set      func(*sqlFilter)
	}{
		"half a file":               {dumpHead + dumpTables[:60], "incomplete", nil},
		"no end":                    {dumpHead + dumpTables, "incomplete", nil},
		"another database half way": {dumpHead + "CREATE TABLE x ();\n\\connect postgres\n" + dumpTables + dumpTail, "connect", nil},
		"a program":                 {dumpHead + "\\! rm -rf /\n" + dumpTables + dumpTail, "psql command", func(f *sqlFilter) { f.refuseCommands = true }},
		"an unknown COPY":           {dumpHead + "COPY x FROM '/etc/passwd';\n" + dumpTables + dumpTail, "COPY", nil},
	} {
		if _, _, err := filter(t, c.in, c.set); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A value of megabytes is one line: it goes through in pieces.
func TestFilterLongLines(t *testing.T) {
	big := strings.Repeat("x", 3<<20)
	in := dumpHead + dumpTables + "COPY public.reports (id, pdf) FROM stdin;\n1\t" + big + "\n2\tsmall\n\\.\n" + dumpTail
	out, info, err := filter(t, in, nil)
	if err != nil || info.Tables["reports"] != 2 || !strings.Contains(out, "1\t"+big+"\n2\tsmall\n") {
		t.Errorf("%v, %v", err, info)
	}
}

func TestBackupNames(t *testing.T) {
	at := time.Date(2026, 3, 1, 3, 0, 0, 0, time.UTC)
	if got := FileName("industrial_edge", at, true); got != "openedge_industrial_edge_20260301_030000.sql.gz.age" {
		t.Error(got)
	}
	if got := FileName("a/../b c", at, false); got != "openedge_a____b_c_20260301_030000.sql.gz" {
		t.Error(got)
	}
	for name, want := range map[string]bool{
		"openedge_industrial_edge_20260301_030000.sql.gz":        true,
		"openedge_industrial_edge_20260301_030000.sql.gz.age":    true,
		"openedge_20260301_030000.sql.gz":                        true, // scripts/backup.sh, before
		"full-backup-20260301-030000.zip":                        true,
		"backup-20260301-030000.zip":                             true,
		"openedge_industrial_edge_20260301_030000.sql.gz.sha256": false,
		".openedge_db_20260301_030000.sql.gz.partial":            false,
		"notes.zip": false, "../full-backup-20260301-030000.zip": false,
	} {
		if IsBackupName(name) != want {
			t.Errorf("IsBackupName(%q) = %v", name, !want)
		}
		if _, err := resolve("/backups", name); (err == nil) != want {
			t.Errorf("resolve(%q): %v", name, err)
		}
	}
	t.Setenv("TZ", "Europe/Rome")
	if got, err := nameTime("openedge_db_20260701_030000.sql.gz"); err != nil || got.UTC().Hour() != 1 {
		t.Errorf("%v, %v", got, err)
	}
}

func TestNormalize(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	id, _ := age.GenerateX25519Identity() //nolint:staticcheck // what age-keygen makes
	got, err := Normalize(map[string]string{
		KeyEnabled: "true", KeySchedule: " 30 2 * * 1-5 ", KeyRetention: "7", KeyAgeRecipient: id.Recipient().String(), KeyTest: "weekly",
		KeyS3Enabled: "true", KeyS3Bucket: "b", KeyS3Prefix: "/a/b/", KeyS3SecretKey: "s3cret", KeyS3Addressing: "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got[KeySchedule] != "30 2 * * 1-5" || got[KeyS3Prefix] != "a/b" || got[KeyS3Addressing] != "auto" || strings.Contains(got[KeyS3SecretKey], "s3cret") {
		t.Errorf("%v", got)
	}
	// Not entered again: the stored one stays.
	if got, err := Normalize(map[string]string{KeyS3SecretKey: ""}); err != nil || len(got) != 0 {
		t.Errorf("%v, %v", got, err)
	}
	for k, v := range map[string]string{
		KeyEnabled: "yes", KeySchedule: "every night", KeyRetention: "0", KeyTest: "daily", KeyAgeRecipient: "hunter2",
		KeyS3Endpoint: "https://host/bucket", KeyS3Addressing: "dns", KeyS3Retention: "-1", "backup_path": "/etc",
	} {
		if _, err := Normalize(map[string]string{k: v}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s = %q: %v", k, v, err)
		}
	}
	for _, v := range []string{"* * * * *", "*/30 * * * *", "0 0 31 2 *"} {
		if _, err := Normalize(map[string]string{KeySchedule: v}); !errors.Is(err, ErrInvalid) {
			t.Errorf("schedule %q: %v", v, err)
		}
	}
	// The private key in the field of the public one, a mistake with
	// consequences.
	if _, err := Normalize(map[string]string{KeyAgeRecipient: id.String()}); err == nil || !strings.Contains(err.Error(), "private key") || strings.Contains(err.Error(), id.String()) {
		t.Errorf("%v", err)
	}
	t.Setenv("ENCRYPTION_KEY", "")
	if _, err := Normalize(map[string]string{KeyS3SecretKey: "s3cret"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a secret without a key to encrypt it: %v", err)
	}
}

func TestNextBackup(t *testing.T) {
	rome, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip(err)
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, rome)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	nightly := Settings{Schedule: "0 3 * * *", ChangedAt: at("2026-06-01 12:00")}
	for name, c := range map[string]struct {
		last []attempt
		want string
	}{
		"just installed":            {nil, "2026-06-02 03:00"},
		"last night":                {[]attempt{{at("2026-06-10 03:00"), true}}, "2026-06-11 03:00"},
		"the server was off a week": {[]attempt{{at("2026-06-03 03:00"), true}}, "2026-06-04 03:00"},
		"failed once":               {[]attempt{{at("2026-06-10 03:00"), false}, {at("2026-06-09 03:00"), true}}, "2026-06-10 03:30"},
		"failed again":              {[]attempt{{at("2026-06-10 03:30"), false}, {at("2026-06-10 03:00"), false}}, "2026-06-10 05:30"},
		"given up until tomorrow": {[]attempt{{at("2026-06-10 05:30"), false}, {at("2026-06-10 03:30"), false}, {at("2026-06-10 03:00"), false}},
			"2026-06-11 03:00"},
		"the schedule changed after": {[]attempt{{at("2026-05-20 03:00"), false}}, "2026-06-02 03:00"},
	} {
		got, err := nextBackup(&nightly, c.last, rome)
		if err != nil || !got.Equal(at(c.want)) {
			t.Errorf("%s: %v, %v, want %s", name, got, err, c.want)
		}
	}
}

// The clocks go forward from 02:00 to 03:00 on 28 March 2027: that night too
// has its backup, and one only.
func TestNextBackupWhenTheClocksGoForward(t *testing.T) {
	rome, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct{ schedule, last, want string }{
		{"0 2 * * *", "2027-03-27 02:00", "2027-03-28 03:00"},
		{"30 2 * * *", "2027-03-27 02:30", "2027-03-28 03:00"},
		{"0 2 * * *", "2027-03-28 03:00", "2027-03-29 02:00"},
		{"0 2 * * 0", "2027-03-21 02:00", "2027-03-28 03:00"},
		{"0 2 * * 1", "2027-03-22 02:00", "2027-03-29 02:00"},
		{"0 3 * * *", "2027-03-27 03:00", "2027-03-28 03:00"},
		{"0 1,2,3 * * *", "2027-03-28 01:00", "2027-03-28 03:00"},
		{"0 1,2,3 * * *", "2027-03-28 03:00", "2027-03-29 01:00"},
		{"0 2 * * *", "2027-10-30 02:00", "2027-10-31 02:00"},
	} {
		last, _ := time.ParseInLocation("2006-01-02 15:04", c.last, rome)
		s := Settings{Schedule: c.schedule, ChangedAt: last.AddDate(0, -1, 0)}
		got, err := nextBackup(&s, []attempt{{last, true}}, rome)
		if err != nil || got.In(rome).Format("2006-01-02 15:04") != c.want {
			t.Errorf("%s, the last one %s: %v, %v, want %s", c.schedule, c.last, got, err, c.want)
		}
	}
	if got := longestWait("0 2 * * *", time.Date(2027, 3, 20, 12, 0, 0, 0, rome), rome); got != 24*time.Hour {
		t.Errorf("the longest wait of every night at 2: %v", got)
	}
}

func TestLongestWait(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	for schedule, want := range map[string]time.Duration{
		"0 3 * * *": 24 * time.Hour, "0 */6 * * *": 6 * time.Hour, "0 3 * * 1-5": 72 * time.Hour, "0 3 * * 0": 7 * 24 * time.Hour,
		"0 8-18 * * 1-5": 62 * time.Hour, "0 3 1 * *": 31 * 24 * time.Hour, "nonsense": 0,
	} {
		if got := longestWait(schedule, now, time.UTC); got != want {
			t.Errorf("%s: %v, want %v", schedule, got, want)
		}
	}
}

func TestTestDue(t *testing.T) {
	at := func(d, h, m int) time.Time { return time.Date(2026, 6, d, h, m, 0, 0, time.UTC) }
	never := time.Time{}
	for name, c := range map[string]struct {
		every             string
		now, last, backup time.Time
		ok, want          bool
	}{
		"first night, backup made":         {TestMonthly, at(2, 3, 10), never, at(3, 3, 0), true, true},
		"backup still to come":             {TestMonthly, at(2, 1, 0), never, at(2, 3, 0), true, false},
		"in the daytime":                   {TestMonthly, at(2, 14, 0), never, at(3, 3, 0), true, false},
		"a week later":                     {TestWeekly, at(9, 3, 10), at(2, 3, 20), at(10, 3, 0), true, true},
		"a week later, monthly":            {TestMonthly, at(9, 3, 10), at(2, 3, 20), at(10, 3, 0), true, false},
		"off":                              {TestOff, at(9, 3, 10), never, at(10, 3, 0), true, false},
		"failed yesterday":                 {TestMonthly, at(3, 3, 10), at(2, 3, 11), at(4, 3, 0), false, true},
		"failed an hour ago":               {TestMonthly, at(3, 4, 10), at(3, 3, 11), at(4, 3, 0), false, false},
		"backups at noon":                  {TestMonthly, at(3, 0, 1), never, at(3, 12, 0), true, true},
		"a backup every hour, at the last": {TestMonthly, at(3, 5, 10), never, at(3, 6, 0), true, true},
	} {
		if got := testDue(c.every, c.now, c.last, c.backup, c.ok); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// A folder that cannot be written, and a disk that is full.
func TestFolder(t *testing.T) {
	e := &Engine{Dir: filepath.Join(t.TempDir(), "backups")}
	if err := e.CheckFolder(); err != nil {
		t.Errorf("a folder to be created: %v", err)
	}
	if left, _ := os.ReadDir(e.Dir); len(left) != 0 {
		t.Errorf("the probe left %v", left)
	}
	if err := e.Room(1 << 60); !errors.Is(err, ErrNoSpace) {
		t.Errorf("an exabyte fits: %v", err)
	}
	e.Dir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(e.Dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if e.CheckFolder() == nil {
		t.Error("a file was taken for a folder")
	}
}

func TestPartialsOfADeadProcess(t *testing.T) {
	e := &Engine{Dir: t.TempDir()}
	old, fresh := e.PartialPath("old"), e.PartialPath("fresh")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	yesterday := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(old, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	e.CleanPartials()
	if _, err := os.Stat(old); err == nil {
		t.Error("the old one is still there")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("the one being written was removed")
	}
}

func TestHumanBytes(t *testing.T) {
	for n, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KB", 5 << 30: "5.0 GB", 3 << 50: "3072.0 TB"} {
		if got := HumanBytes(n); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestInspectSaysWhatIsWrong(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := []byte(dumpHead + dumpTables + dumpTail)
	if info, err := Inspect(write("good", gz(t, good)), ""); err != nil || info.Tables["users"] != 2 || info.Rows != 4 {
		t.Errorf("%+v, %v", info, err)
	}
	if _, err := Inspect(write("plain", good), ""); err != nil {
		t.Errorf("the bare SQL: %v", err)
	}
	if _, err := Inspect(write("custom", []byte("PGDMP....")), ""); err == nil || !strings.Contains(err.Error(), "pg_restore") {
		t.Errorf("a custom dump: %v", err)
	}
	if _, err := Inspect(filepath.Join(dir, "missing"), ""); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%v", err)
	}
}

// A changed byte can turn the text into something the filter refuses: the
// administrator must read that the file is damaged, not that it is suspect.
func TestInspectSaysDamaged(t *testing.T) {
	sql := []byte("--\n-- PostgreSQL database dump\n--\nCOPY public.tags (id) FROM PROGRAM 'x';\n-- PostgreSQL database dump complete\n")
	whole := gz(t, sql)
	broken := bytes.Clone(whole)
	broken[len(broken)-6] ^= 0xff // the checksum
	for want, content := range map[string][]byte{"refused": whole, "damaged": broken} {
		path := filepath.Join(t.TempDir(), "x.sql.gz")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := inspect(path, nil, nil, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}
