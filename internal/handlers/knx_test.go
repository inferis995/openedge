package handlers

import (
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestKNXWantedFromPoint(t *testing.T) {
	w, err := wantedFromPoint(&KNXImportPoint{Address: "1/2/1", DPT: "DPST-1-1", WriteAddress: "1/2/0", Name: "Luce cucina"})
	if err != nil || w.code != "1/2/1:1.001>1/2/0" || w.dataType != "BOOL" || w.alias != "Luce cucina" {
		t.Errorf("%+v %v", w, err)
	}
	w, err = wantedFromPoint(&KNXImportPoint{Address: "1/1/1", DPT: "9.001"})
	if err != nil || w.unit != "°C" || w.alias != "1/1/1" || w.dataType != "REAL" {
		t.Errorf("%+v %v", w, err)
	}
	if _, err := wantedFromPoint(&KNXImportPoint{Address: "1/1/1", DPT: "26.001"}); err == nil {
		t.Error("an unsupported type accepted")
	}
}

//nolint:gocyclo // one import after the other on one gateway
func TestKNXImport(t *testing.T) {
	db, sent, call := importBench(t, "KNX_IP", func(db *sql.DB, sent *reloads) gin.HandlerFunc { return NewKNXHandler(db, sent).Import })
	if _, err := db.ExecContext(t.Context(), `INSERT INTO tags (gateway_id, code, alias, data_type) VALUES
		(71, '1/1/1:9.001', 'Temperatura', 'REAL'), (71, 'not an address yet', 'stato', 'BOOL')`); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 120)
	ets := `<GroupAddress-Export xmlns="http://knx.org/xml/ga-export/01"><GroupRange Name="Piano terra">
		<GroupAddress Name="Temperatura soggiorno" Address="1/1/1" DPTs="DPST-9-1" />
		<GroupAddress Name="Stato" Address="1/2/1" DPTs="DPST-1-1" />
		<GroupAddress Name="Energia" Address="1/4/1" DPTs="DPST-13-13" />
		<GroupAddress Name="Contatore" Address="1/4/2" DPTs="DPST-12-1" />
		<GroupAddress Name="Allarme" Address="1/5/1" DPTs="DPST-26-1" />
		<GroupAddress Name="` + long + `" Address="1/6/1" DPTs="DPST-16-0" />
		<GroupAddress Name="` + long + `" Address="1/6/2" DPTs="DPT-7" />
	</GroupRange></GroupAddress-Export>`
	body := func(more string) string {
		return fmt.Sprintf(`{"ets_base64": %q%s}`, base64.StdEncoding.EncodeToString([]byte(ets)), more)
	}
	if r := call(body(`, "preview": true`)); r.Status != 200 || r.Created != 0 || len(*sent) != 0 {
		t.Errorf("a preview: %+v, the driver was told %v", r, *sent)
	}
	if r := call(body("")); r.Status != 200 || r.Created != 5 || r.Skipped != 1 || len(r.Errors) != 0 {
		t.Errorf("%+v", r)
	}
	want := `Temperatura|1/1/1:9.001|REAL|
stato|not an address yet|BOOL|
Stato 1/2/1|1/2/1:1.001|BOOL|
Energia|1/4/1:13.013|DINT|kWh
Contatore|1/4/2:12.001|UDINT|
` + long[:100] + `|1/6/1:16.000|STRING|
` + long[:90] + ` 1/6/2|1/6/2:7.000|UINT|`
	if got := tagsOf(t, db); got != want {
		t.Errorf("tags:\n%s\nwant:\n%s", got, want)
	}
	// All at once, and the driver told once.
	if len(*sent) != 1 || (*sent)[0] != "sys/command/reload/71" {
		t.Errorf("the driver was told %v", *sent)
	}
	// By hand: what cannot be a tag is said, and does not stop the others.
	r := call(`{"points": [{"address": "1/3/1", "dpt": "5.001", "name": "Tapparella", "write_address": "1/3/0"}, {"address": "1/2/1", "dpt": "1.001"},
		{"address": "1/3/2", "dpt": "99.001"}, {"address": "1/3/3", "dpt": "9.001", "unit": "` + long + `"}, {"address": "1/3/4", "dpt": "9.001"}]}`)
	if r.Created != 2 || r.Skipped != 1 || len(r.Errors) != 2 || !strings.Contains(r.Errors[0], "99.001 is not supported") || !strings.Contains(r.Errors[1], "1/3/3:9.001: the unit is longer") {
		t.Errorf("%+v", r)
	}
	if got := tagsOf(t, db); !strings.HasSuffix(got, "Tapparella|1/3/1:5.001>1/3/0|REAL|%\n1/3/4|1/3/4:9.001|REAL|°C") {
		t.Errorf("tags:\n%s", got)
	}
	var authors string
	if err := db.QueryRowContext(t.Context(), `SELECT string_agg(DISTINCT r.username || ' ' || r.source, ', ') FROM tag_revisions r JOIN tags t ON t.id = r.tag_id
		WHERE t.alias NOT IN ('Temperatura', 'stato')`).Scan(&authors); err != nil || authors != "anna cli" {
		t.Errorf("created by %q %v", authors, err)
	}
	if r := call(`{"ets_base64": "%%%"}`); r.Status != 400 {
		t.Errorf("%+v", r)
	}
}
