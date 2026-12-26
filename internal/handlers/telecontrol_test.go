package handlers

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestTelecontrolKeys(t *testing.T) {
	for _, c := range []struct{ dt, code, key string }{
		{"IEC_104", "1/1001:sp", "1/1001"}, {"IEC_104", "1/1001:dp>5001", "1/1001"},
		{"DNP3", "30/5", "30/5"}, {"DNP3", "1/0:trip_close>12/0", "1/0"}, {"DNP3", "12/3", "12/3"},
	} {
		if got := telecontrolKey(c.dt, c.code); got != c.key {
			t.Errorf("%s %s: %s", c.dt, c.code, got)
		}
	}
	if got := netExpression([]int{3, 4}, []int{7}); got != "t3 + t4 - t7" {
		t.Errorf("net expression %q", got)
	}
}

func TestTelecontrolImport(t *testing.T) {
	for _, c := range []struct{ driver, points, body, want, errors string }{
		{"IEC_104", `('1/1001', 'sp', 'M_SP_TB_1'), ('1/1002', 'dp', 'M_DP_NA_1'), ('1/2001', 'me_nc', 'M_ME_NC_1'), ('1/3001', 'it', 'M_IT_NA_1'), ('1/1005', 'bo', 'M_BO_NA_1')`,
			`{"all": true, "points": [{"address": "1/1001"}, {"code": "1/5001:sc", "name": "Pompa"}, {"code": "1/6001:se_nb"}, {"address": "1/9"},
				{"code": "1/3002:it", "data_type": "BOOL"}, {"code": "7"}, {"code": "1/7", "data_type": "COMPLEX"}]}`,
			`ioa_1_1005|1/1005:bo|UDINT|
ioa_1_1002|1/1002:dp|BOOL|
ioa_1_3001|1/3001:it|DINT|
ioa_1_2001|1/2001:me_nc|REAL|
ioa_1_1001|1/1001:sp|BOOL|
Pompa|1/5001:sc|BOOL|
1/6001:se_nb|1/6001:se_nb|INT|`,
			"1/9 was not reported; an integrated total; common address/object address; COMPLEX"},
		{"DNP3", `('1/0', 'bi', 'g1v2'), ('3/1', 'dbi', 'g3v2'), ('20/0', 'counter', 'g20v1'), ('30/2', 'ai', 'g30v5'), ('110/0', 'string', 'g110v8')`,
			`{"points": [{"address": "1/0", "name": "Interruttore"}, {"address": "3/1"}, {"address": "20/0"}, {"address": "30/2", "data_type": "lreal"}, {"address": "110/0"},
				{"code": "12/4"}, {"code": "41/4:int16", "name": "Setpoint"}, {"code": "1/0>12/0"}, {"address": "20/0", "data_type": "DINT"}, {"code": "2/0"}]}`,
			`Interruttore|1/0|BOOL|
dbi_3_1|3/1|INT|
counter_20_0|20/0|UDINT|
ai_30_2|30/2|LREAL|
string_110_0|110/0|STRING|
12/4|12/4|BOOL|
Setpoint|41/4:int16|REAL|`,
			"is a counter: its tag is UDINT; the group"},
	} {
		db, sent, call := importBench(t, c.driver, func(db *sql.DB, sent *reloads) gin.HandlerFunc { return NewTelecontrolHandler(db, sent).Import })
		if _, err := db.ExecContext(t.Context(), `INSERT INTO telecontrol_points (gateway_id, address, kind, type_name)
			SELECT 71, * FROM (VALUES `+c.points+`) v`); err != nil {
			t.Fatal(err)
		}
		r := call(c.body)
		if r.Skipped != 1 || len(*sent) != 1 {
			t.Errorf("%s: %+v, %d reloads", c.driver, r, len(*sent))
		}
		if got := tagsOf(t, db); got != c.want {
			t.Errorf("%s: the tags are\n%s\nwant\n%s", c.driver, got, c.want)
		}
		wrong := strings.Split(c.errors, "; ")
		if len(r.Errors) != len(wrong) {
			t.Errorf("%s: %d errors: %q", c.driver, len(r.Errors), r.Errors)
			continue
		}
		for i, want := range wrong {
			if !strings.Contains(r.Errors[i], want) {
				t.Errorf("%s: %q, want %q", c.driver, r.Errors[i], want)
			}
		}
	}
}
