package handlers

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/mbus"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// meterDriver is the broker of an M-Bus gateway: what it is told, and what it
// finds in the database at that moment.
type meterDriver struct {
	told []string
	on   func(topic string) error
}

func (d *meterDriver) Publish(topic string, payload interface{}) error {
	d.told = append(d.told, topic+" "+payload.(string))
	if d.on != nil {
		return d.on(topic)
	}
	return nil
}

func (d *meterDriver) PublishWithQoS(topic string, payload interface{}, _ byte, _ bool) error {
	return d.Publish(topic, payload)
}

// meterGateway is the gateway 73 in a database, and a way to call its routes.
func meterGateway(t *testing.T, driver string) (*sql.DB, func(f gin.HandlerFunc, meter, body string) (int, string)) {
	t.Helper()
	db := dbtest.Open(t)
	exec(t, db, `INSERT INTO organizations (id, name) VALUES (73, 'Org');
		INSERT INTO sites (id, org_id, name) VALUES (73, 73, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (73, 73, 'Area')`)
	exec(t, db, `INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (73, 73, 'Meters', $1, '{}')`, driver)
	return db, func(f gin.HandlerFunc, meter, body string) (int, string) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		c.Request.Header.Set("User-Agent", "openedge-cli/1")
		c.Params = gin.Params{{Key: "id", Value: "73"}, {Key: "meter", Value: meter}}
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": 73.0, "username": "anna"})
		c.Set(middleware.ContextKeyOrganizationID, 73)
		f(c)
		c.Writer.WriteHeaderNow()
		return w.Code, w.Body.String()
	}
}

func exec(t *testing.T, db *sql.DB, query string, args ...interface{}) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func text(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	var s sql.NullString
	if err := db.QueryRowContext(t.Context(), query).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s.String
}

// recordsJSON is what a driver stores of a telegram.
func recordsJSON(t *testing.T, telegram string) string {
	t.Helper()
	b, err := hex.DecodeString(strings.Join(strings.Fields(telegram), ""))
	if err != nil {
		t.Fatal(err)
	}
	records, _ := mbus.ParseRecords(b)
	out, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

const tagsMade = `SELECT string_agg(concat_ws(' | ', t.code, t.alias, t.data_type, t.eu_unit, t.historize::text, r.username, r.source), E'\n' ORDER BY t.sort_order)
	FROM tags t JOIN tag_revisions r ON r.tag_id = t.id`

func imported(t *testing.T, body string) string {
	t.Helper()
	var out struct {
		Meters []struct {
			Imported []int
			Records  []struct{ Value json.RawMessage }
		}
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Meters) == 0 {
		t.Fatalf("%s: %v", body, err)
	}
	b, _ := json.Marshal(out.Meters[0].Imported)
	return string(b)
}

func TestMBusImport(t *testing.T) {
	db, call := meterGateway(t, "MBUS")
	exec(t, db, `INSERT INTO mbus_meters (gateway_id, address, primary_address, secondary, medium_name, records) VALUES (73, '5', 5, '12345678', 'heat (outlet)', $1)`,
		recordsJSON(t, `0C06 56341200  0C0E 00100000  4C06 00001200  1C2B 00500000  0A5A ACAC  046D 0A0C1F05
			0407 FFFFFF7F  47FD3A 0102030405060708  0CFF01 11223344  8C1006 01000000  0D13 08 3837363534333231  02`))
	driver := &meterDriver{}
	h := NewMBusHandler(db, driver)

	// The whole meter is what it measures now, a broken sensor included. A tag
	// somebody made by the header of a record is not made again by its place.
	exec(t, db, `INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (73, '5/0406', 'Not one of it', 'REAL'), (73, '5/0C06', 'Energia', 'REAL')`)
	if code, body := call(h.Import, "", `{"meters": ["5", "9"], "points": [{"address": "5", "record": 2}, {"address": "5", "record": 5, "name": "Orologio"}, {"address": "5", "record": 99}]}`); code != http.StatusOK ||
		body != `{"created":5,"errors":["meter 9 was not found by a scan","record 5/99 was not found by a scan"],"skipped":1}` {
		t.Errorf("%d %s", code, body)
	}
	want := `5/0406 | Not one of it | REAL |  | false |  | 
5/0C06 | Energia | REAL |  | false |  | 
5/1 | Heat (outlet) 12345678 Energy | LREAL | MJ | true | anna | cli
5/4 | Heat (outlet) 12345678 Flow temperature | REAL | °C | true | anna | cli
5/6 | Heat (outlet) 12345678 Energy 5/6 | LREAL | kWh | true | anna | cli
5/2 | Heat (outlet) 12345678 Energy (storage 1) | LREAL | kWh | true | anna | cli
5/5 | Orologio | STRING |  | false | anna | cli`
	if got := text(t, db, tagsMade); got != want {
		t.Errorf("made\n%s\nand not\n%s", got, want)
	}
	if want := []string{"sys/command/reload/73 reload"}; !slices.Equal(driver.told, want) {
		t.Errorf("the driver was told %q", driver.told)
	}
	code, body := call(h.Meters, "", "")
	if got := imported(t, body); code != http.StatusOK || got != "[0,1,2,4,5,6]" {
		t.Errorf("%d: the records that are tags: %s", code, got)
	}
	if !strings.Contains(body, `"value":578437695752307201`) {
		t.Errorf("a counter of 64 bits lost digits: %s", body)
	}

	// A second time there is nothing to make, nor to tell.
	if _, body := call(h.Import, "", `{"meters": ["5"]}`); body != `{"created":0,"errors":[],"skipped":4}` {
		t.Error(body)
	}
	if len(driver.told) != 1 {
		t.Errorf("the driver was told %q", driver.told)
	}
}

// What the search writes comes after the request for it.
func TestMBusDiscover(t *testing.T) {
	db, call := meterGateway(t, "MBUS")
	driver := &meterDriver{}
	h := NewMBusHandler(db, driver)
	const state = `SELECT concat_ws(' ', status, error) FROM mbus_discovery WHERE gateway_id = 73`

	driver.on = func(string) error {
		exec(t, db, `UPDATE mbus_discovery SET status = 'running' WHERE gateway_id = 73`)
		return nil
	}
	if code, body := call(h.Discover, "", ``); code != http.StatusAccepted {
		t.Errorf("%d %s", code, body)
	}
	if got := text(t, db, state); got != "running" {
		t.Errorf("the search is %q", got)
	}
	if want := []string{`sys/mbus/discover/73 {"mode":"both","low":null,"high":null}`}; !slices.Equal(driver.told, want) {
		t.Errorf("the driver was told %q", driver.told)
	}

	driver.on = func(string) error { return errors.New("no broker") }
	if code, body := call(h.Discover, "", `{"mode": "primary", "low": 1, "high": 9}`); code != http.StatusServiceUnavailable {
		t.Errorf("%d %s", code, body)
	}
	if got := text(t, db, state); got != "error the driver was not reached" {
		t.Errorf("the search is %q", got)
	}
	for _, body := range []string{`{"mode": "all"}`, `{"low": 251}`, `{"low": 9, "high": 3}`, `{"low": "1"}`} {
		if code, _ := call(h.Discover, "", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
}

// A wireless meter sends its records now in one telegram, now in another: its
// tags name them by their header.
func TestWMBusImport(t *testing.T) {
	db, call := meterGateway(t, "WMBUS")
	exec(t, db, `INSERT INTO wmbus_meters (gateway_id, meter_id, medium_name, mode, decrypted, records, error, last_seen) VALUES
		(73, '12345678', 'water', 'T1', true, $1, NULL, now()), (73, '99887766', 'water', 'T1', false, NULL, 'encrypted: the meter has no key', now() - interval '1 minute')`,
		recordsJSON(t, `0C13 45230100  4C13 00100000  0B3B 000100  0459 00000000`))
	exec(t, db, `INSERT INTO tags (gateway_id, code, alias, data_type) VALUES (73, '12345678/3', 'Mandata', 'REAL')`)
	driver := &meterDriver{}
	h := NewWMBusHandler(db, driver)

	if code, body := call(h.Import, "", `{"meters": ["12345678", "99887766"], "points": [{"meter": "12345678", "record": 1}, {"meter": "12345678", "record": 2}, {"meter": "5", "record": 0}]}`); code != http.StatusOK ||
		body != `{"created":3,"errors":["meter 99887766: no records yet (encrypted? give it its key)","record 5/0 was not heard"],"skipped":2}` {
		t.Errorf("%d %s", code, body)
	}
	want := `12345678/3 | Mandata | REAL |  | false |  | 
12345678/0C13 | Water 12345678 Volume | LREAL | m³ | true | anna | cli
12345678/0B3B | Water 12345678 Volume flow | REAL | m³/h | true | anna | cli
12345678/4C13 | Water 12345678 Volume (storage 1) | LREAL | m³ | true | anna | cli`
	if got := text(t, db, tagsMade); got != want {
		t.Errorf("made\n%s\nand not\n%s", got, want)
	}
	if want := []string{"sys/command/reload/73 reload"}; !slices.Equal(driver.told, want) {
		t.Errorf("the driver was told %q", driver.told)
	}
	if code, body := call(h.Meters, "", ""); code != http.StatusOK || imported(t, body) != "[0,1,2,3]" {
		t.Errorf("%d: the records that are tags: %s", code, imported(t, body))
	} else if !strings.Contains(body, `"encrypted":true`) {
		t.Errorf("the meter without a key is not said encrypted: %s", body)
	}
}

func TestWMBusKeys(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	db, call := meterGateway(t, "WMBUS")
	driver := &meterDriver{}
	h := NewWMBusHandler(db, driver)
	for _, c := range []struct {
		meter, body string
		code        int
	}{
		{"12345678", `{"key": "0011"}`, http.StatusBadRequest},
		{"1234", `{"key": "000102030405060708090A0B0C0D0E0F"}`, http.StatusBadRequest},
		{"12345678", `{"key": "00010203-04050607-08090a0b-0c0d0e0f"}`, http.StatusOK},
	} {
		if code, body := call(h.SetKey, c.meter, c.body); code != c.code {
			t.Errorf("%s %s: %d %s", c.meter, c.body, code, body)
		}
	}
	if code, _ := call(h.DeleteKey, "12345678", ""); code != http.StatusNoContent {
		t.Errorf("deleted: %d", code)
	}
	if code, _ := call(h.DeleteKey, "12345678", ""); code != http.StatusNotFound {
		t.Errorf("deleted twice: %d", code)
	}
	if want := []string{"sys/command/reload/73 reload", "sys/command/reload/73 reload"}; !slices.Equal(driver.told, want) {
		t.Errorf("the driver was told %q", driver.told)
	}
}
