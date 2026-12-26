package main

import (
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver/drivertest"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/wmbus/wmbussim"
)

const (
	key1 = "000102030405060708090A0B0C0D0E0F"
	key2 = "F0E1D2C3B4A5968778695A4B3C2D1E0F"
)

func receiver(t *testing.T) (*wmbussim.Stick, map[string]interface{}) {
	t.Helper()
	s, err := wmbussim.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Complain = t.Errorf
	t.Cleanup(s.Close)
	return s, map[string]interface{}{"transport": "tcp", "host": "127.0.0.1", "port": s.Port()}
}

func TestDriver(t *testing.T) {
	stick, conn := receiver(t)
	b := drivertest.Start(t, "wmbus", newProtocol, conn,
		drivertest.Tag(1, "11111111/0", "REAL"),
		drivertest.Tag(2, "11111111/4C13", "REAL"),
		drivertest.Tag(3, "11111111/046D", "STRING"),
		drivertest.Tag(4, "11111111/0C78", "STRING"),
		drivertest.Tag(5, "22222222/0", "REAL"), // encrypted
		drivertest.Tag(6, "33333333/0", "REAL"), // in a format that is not read
		drivertest.Tag(7, "5/0", "REAL"),
		drivertest.Tag(8, "11111111/0C78", "REAL"))
	b.WantState("online")
	b.WantBad(7, nil, models.ReasonConfig)
	b.WantBad(8, nil, models.ReasonConfig)

	plain := wmbussim.Meter{ID: "11111111", Medium: 7}
	stick.Receive(plain.Telegram("0C13 45230100 4C13 00000100 046D 1E0E453C"))
	b.Want(1, 12.345)
	b.Want(2, 10)
	b.Want(3, "2026-12-05T14:30")
	b.WantBad(4, nil, models.ReasonNoData) // not in this telegram
	// The other telegram of the same meter: what it does not have stays.
	stick.Receive(plain.Telegram("0C13 46230100 0C78 78563412"))
	b.Want(4, "12345678")
	b.Want(1, 12.346)
	b.Want(2, 10)
	b.Want(3, "2026-12-05T14:30")

	secret := wmbussim.Meter{ID: "22222222", Medium: 7, Key: key1}
	stick.Receive(secret.Telegram("0C13 45230100"))
	b.WantBad(5, nil, models.ReasonConfig)
	if !strings.Contains(b.Problems(), "tag 5: encrypted: the meter has no key") {
		t.Error(b.Problems())
	}
	other := wmbussim.Meter{ID: "33333333", Medium: 7}
	compact := other.Telegram("0C13 45230100")
	compact[9] = 0x79
	stick.Receive(compact)
	b.WantBad(6, nil, models.ReasonDevice)
	// It sends full telegrams too: the compact ones do no harm.
	stick.Receive(other.Telegram("0C13 45230100"))
	b.Want(6, 12.345)
	stick.Receive(compact)
	stick.Receive(plain.Telegram("0C13 47230100"))
	b.Want(1, 12.347)
	b.Want(6, 12.345)

	// What the meter says of itself.
	plain.Status = 0x08
	stick.Receive(plain.Telegram("0C13 48230100"))
	b.WantBad(1, 12.347, models.ReasonDevice)
	plain.Status = 0x04
	stick.Receive(plain.Telegram("0C13 49230100"))
	if !drivertest.Eventually(func() bool {
		v, _ := b.Last(1)
		return v.Quality == models.QualityUncertain && v.Reason == models.ReasonDevice && drivertest.Same(v.Value, 12.349)
	}) {
		t.Error("a low battery is not said")
	}
	if res := b.Write(1, 5); res.Success {
		t.Error("a meter was written")
	}
}

func TestRepeaters(t *testing.T) {
	stick, conn := receiver(t)
	b := drivertest.Start(t, "wmbus", newProtocol, conn, drivertest.Tag(1, "11111111/0", "REAL"))
	b.WantState("online")
	m := wmbussim.Meter{ID: "11111111", Medium: 7}
	first, second, third := m.Telegram("0C13 00100000"), m.Telegram("0C13 00200000"), m.Telegram("0C13 00300000")
	for _, telegram := range [][]byte{first, first, second, wmbussim.Repeated(first), wmbussim.Repeated(second), third, second} {
		stick.Receive(telegram)
	}
	b.Want(1, 3)
	time.Sleep(200 * time.Millisecond)
	var got []interface{}
	for _, v := range b.Samples(1) {
		got = append(got, v.Value)
	}
	if s := fmt.Sprint(got); s != "[1 2 3]" {
		t.Errorf("published %s: each telegram counts once, in its order", s)
	}
}

func TestReceiverLost(t *testing.T) {
	stick, conn := receiver(t)
	conn["stale_after_s"] = 1
	b := drivertest.Start(t, "wmbus", newProtocol, conn, drivertest.Tag(1, "11111111/0", "REAL"), drivertest.Tag(2, "22222222/0", "REAL"))
	b.WantState("online")
	m := wmbussim.Meter{ID: "11111111", Medium: 7}
	stick.Receive(m.Telegram("0C13 00100000"))
	b.Want(1, 1)
	b.WantBad(1, 1, models.ReasonStale) // it is no longer heard
	b.WantBad(2, nil, models.ReasonStale)
	stick.Receive(m.Telegram("0C13 00200000"))
	b.Want(1, 2)
	stick.Close()
	b.WantState("error")
	b.WantBad(1, 2, models.ReasonComm)
}

func TestReconfiguration(t *testing.T) {
	one, conn := receiver(t)
	two, conn2 := receiver(t)
	b := drivertest.Start(t, "wmbus", newProtocol, conn, drivertest.Tag(1, "11111111/0", "REAL"))
	b.WantState("online")
	m := wmbussim.Meter{ID: "11111111", Medium: 7}
	one.Receive(m.Telegram("0C13 00100000 0B3B 500000"))
	b.Want(1, 1)
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) {
		*tags = append(*tags, drivertest.Tag(2, "11111111/0B3B", "REAL"), drivertest.Tag(3, "11111111/0C78", "STRING"))
	})
	// What the meter said last is there at once: the next telegram may be
	// hours away.
	b.Want(2, 0.05)
	b.WantBad(3, nil, models.ReasonNoData)
	said := len(b.Samples(2))
	b.Change(func(_ *models.Gateway, tags *[]models.Tag) { (*tags)[1].DataType = "LREAL" })
	if !drivertest.Eventually(func() bool { return len(b.Samples(2)) == said+1 }) {
		t.Error("a type that was changed waits for the next telegram")
	}
	one.Receive(m.Telegram("0C13 00200000 0B3B 500000"))
	b.Want(1, 2)
	b.Want(2, 0.05)
	one.Lock()
	if one.Connections != 1 {
		t.Errorf("a new tag made %d connections", one.Connections)
	}
	one.Unlock()
	b.Change(func(g *models.Gateway, _ *[]models.Tag) {
		g.ConnectionConfig = conn2
		g.ConnectionConfig["mode"] = "S1"
	})
	if !drivertest.Eventually(func() bool { two.Lock(); defer two.Unlock(); return two.Mode == 0 }) {
		t.Error("the new receiver was not set to S1")
	}
	b.WantState("online")
	two.Receive(m.Telegram("0C13 00300000"))
	b.Want(1, 3)
	b.Change(func(g *models.Gateway, _ *[]models.Tag) { g.ConnectionConfig = map[string]interface{}{} })
	b.WantBad(1, 3, models.ReasonConfig)
	b.WantState("error")
}

// withDB is a driver that has the database, with a gateway 1 in it.
func withDB(t *testing.T) (*sql.DB, func(*fielddriver.Runtime) fielddriver.Protocol) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	db := dbtest.Open(t)
	exec1(t, db, `INSERT INTO organizations (id, name) VALUES (77, 'O')`)
	exec1(t, db, `INSERT INTO sites (id, org_id, name) VALUES (77, 77, 'S')`)
	exec1(t, db, `INSERT INTO areas (id, site_id, name) VALUES (77, 77, 'A')`)
	exec1(t, db, `INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (1, 77, 'G', 'WMBUS', '{}')
		ON CONFLICT (id) DO UPDATE SET driver_type = 'WMBUS'`)
	return db, func(r *fielddriver.Runtime) fielddriver.Protocol {
		r.DB = dbtest.AsDriver(t, db)
		return newProtocol(r)
	}
}

func exec1(t *testing.T, db *sql.DB, query string, args ...interface{}) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func setKey(t *testing.T, db *sql.DB, meter, key string) {
	t.Helper()
	stored, err := crypto.SealWith(crypto.GatewayKey(1), key)
	if err != nil {
		t.Fatal(err)
	}
	exec1(t, db, `INSERT INTO wmbus_keys (gateway_id, meter_id, key_enc) VALUES (1, $1, $2)
		ON CONFLICT (gateway_id, meter_id) DO UPDATE SET key_enc = EXCLUDED.key_enc`, meter, stored)
}

// catalog is a meter as it is stored.
func catalog(t *testing.T, db *sql.DB, meter string) string {
	t.Helper()
	var s string
	err := db.QueryRowContext(t.Context(), `SELECT concat_ws(' ', manufacturer, medium_name, mode, rssi_dbm, security, decrypted, telegrams, error,
		(SELECT string_agg(concat(r->>'index', '=', r->>'key', ':', r->>'value'), ',') FROM jsonb_array_elements(records) r))
		FROM wmbus_meters WHERE gateway_id = 1 AND meter_id = $1`, meter).Scan(&s)
	if err != nil {
		return err.Error()
	}
	return s
}

func wantCatalog(t *testing.T, db *sql.DB, meter, want string) {
	t.Helper()
	if !drivertest.Eventually(func() bool { return catalog(t, db, meter) == want }) {
		t.Errorf("%s: %q, want %q", meter, catalog(t, db, meter), want)
	}
}

func TestKeys(t *testing.T) {
	db, newP := withDB(t)
	stick, conn := receiver(t)
	conn["max_meters"] = 2
	b := drivertest.Start(t, "wmbus", newP, conn, drivertest.Tag(1, "11111111/0", "REAL"))
	b.WantState("online")
	m := wmbussim.Meter{ID: "11111111", Medium: 7, Key: key1}
	reload := func() {
		before := b.Runtime.Config()
		b.Runtime.Reload()
		if !drivertest.Eventually(func() bool { return b.Runtime.Config() != before }) {
			t.Fatal("not configured again")
		}
		time.Sleep(200 * time.Millisecond) // the configuration is there a moment before the keys
	}
	stick.Receive(m.Telegram("0C13 00100000"))
	b.WantBad(1, nil, models.ReasonConfig)
	wantCatalog(t, db, "11111111", "KAM water T1 -60 5 f 1 encrypted: the meter has no key")

	setKey(t, db, "11111111", key2)
	reload()
	stick.Receive(m.Telegram("0C13 00200000"))
	b.WantBad(1, nil, models.ReasonConfig)
	if !drivertest.Eventually(func() bool { return strings.Contains(b.Problems(), "the key does not decrypt") }) {
		t.Error(b.Problems())
	}

	setKey(t, db, "11111111", key1)
	reload()
	stick.Receive(m.Telegram("0C13 00300000 0C13 00900000")) // two with a header: the first is the tag's
	b.Want(1, 3)
	wantCatalog(t, db, "11111111", "KAM water T1 -60 5 t 3 0=0C13:3")

	// The key was stored with another ENCRYPTION_KEY.
	exec1(t, db, `UPDATE wmbus_keys SET key_enc = 'enc:v1:YWJjZA=='`)
	reload()
	stick.Receive(m.Telegram("0C13 00400000"))
	b.WantBad(1, 3, models.ReasonConfig)
	if !drivertest.Eventually(func() bool { return strings.Contains(b.Problems(), "enter it again") }) {
		t.Error(b.Problems())
	}
	exec1(t, db, `DELETE FROM wmbus_keys`)
	reload()
	stick.Receive(m.Telegram("0C13 00500000"))
	if !drivertest.Eventually(func() bool { return strings.Contains(b.Problems(), "the meter has no key") }) {
		t.Error(b.Problems())
	}

	// The meters of the neighbors: as many as are allowed, and stored now and
	// then.
	near := wmbussim.Meter{ID: "22222222", Medium: 4}
	stick.Receive(near.Telegram("0C06 00100000"))
	wantCatalog(t, db, "22222222", "KAM heat (outlet) T1 -60 0 t 1 0=0C06:1000")
	stick.Receive(near.Telegram("0C06 00200000"))
	far := wmbussim.Meter{ID: "33333333", Medium: 4}
	stick.Receive(far.Telegram("0C06 00100000"))
	time.Sleep(200 * time.Millisecond)
	if got := catalog(t, db, "22222222"); got != "KAM heat (outlet) T1 -60 0 t 1 0=0C06:1000" {
		t.Errorf("stored again at once: %s", got)
	}
	if got := catalog(t, db, "33333333"); got != sql.ErrNoRows.Error() {
		t.Errorf("one meter too many: %s", got)
	}
}

// python starts the receiver of the acceptance run, on a pseudo-terminal: its
// telegrams are encrypted by pycryptodome.
func python(t *testing.T) (device, control string) {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" || exec.CommandContext(t.Context(), py, "-c", "import Crypto.Cipher").Run() != nil {
		t.Skip("OPENEDGE_BACNET_PYTHON does not name a Python with pycryptodome")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	control = l.Addr().String()
	_ = l.Close()
	_, port, _ := net.SplitHostPort(control)
	path := t.TempDir() + "/tty"
	cmd := exec.CommandContext(t.Context(), py, "-I", "../../test/acceptance/wmbussim.py", "--path-file", path, "--control", port, "--interval", "0.5")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if !drivertest.Eventually(func() bool {
		b, _ := os.ReadFile(path)
		device = strings.TrimSpace(string(b))
		return device != ""
	}) {
		t.Fatal("the simulator does not start")
	}
	return device, control
}

func TestAgainstPython(t *testing.T) {
	device, control := python(t)
	db, newP := withDB(t)
	setKey(t, db, "12345678", key1)
	setKey(t, db, "87654321", key2)
	b := drivertest.Start(t, "wmbus", newP, map[string]interface{}{"device": device, "mode": "T1"},
		drivertest.Tag(1, "12345678/0C13", "REAL"), drivertest.Tag(2, "12345678/2", "REAL"),
		drivertest.Tag(3, "87654321/0", "REAL"), drivertest.Tag(4, "87654321/0B2D", "INT"), drivertest.Tag(5, "87654321/0A5A", "REAL"),
		drivertest.Tag(6, "11223344/0", "REAL"), drivertest.Tag(7, "99887766/0", "REAL"))
	b.WantState("online")
	b.Want(1, 12.345)
	b.Want(2, 10)
	b.Want(3, 1250)
	b.Want(4, 1500)
	b.Want(5, 65.2)
	b.Want(6, 98.765)
	b.WantBad(7, nil, models.ReasonConfig)
	resp, err := http.Get("http://" + control + "/set?meter=12345678&volume=12.5")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	b.Want(1, 12.5)
	if s := catalog(t, db, "87654321"); !strings.HasPrefix(s, "ELS heat (outlet) T1 -60 -1 t ") {
		t.Error(s)
	}
}
