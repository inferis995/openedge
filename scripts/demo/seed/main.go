// Command seed fills an OpenEdge server with a realistic demo plant: a dairy
// with a production line, utilities and an office building, a week of
// history, alarms, OEE, production orders on the schedule, a master recipe,
// non-conformities and a CAPA, energy meters, an air handling unit with HVAC
// faults, an OT security assessment and an OT asset inventory with zones.
//
// Everything goes through the public REST API, plus MQTT for the values (the
// way a driver delivers them). It is idempotent: what already exists, by
// name or code, is reused, so running it twice does not duplicate anything.
//
//	go run ./scripts/demo/seed -url http://localhost:8081 -password '…' \
//	    -mqtt tcp://localhost:18830 -mqtt-user core-api -mqtt-password '…'
//
// See scripts/demo/README.md. It is a demo tool: never point it at a
// production organization.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/ralph/industrial-edge-middleware/internal/topics"
)

var (
	baseURL  = flag.String("url", "http://localhost:8081", "core-api base URL (no /api)")
	user     = flag.String("user", "admin", "global administrator")
	password = flag.String("password", os.Getenv("OPENEDGE_ADMIN_PASSWORD"), "its password (or OPENEDGE_ADMIN_PASSWORD)")
	orgName  = flag.String("org", "Caseificio Valpadana S.p.A.", "demo organization")
	demoUser = flag.String("demo-user", "demo", "organization administrator created for the demo")
	demoPass = flag.String("demo-password", "Demo-Plant-2026!", "its password")
	mqttURL  = flag.String("mqtt", "", "broker for values, e.g. tcp://localhost:18830 (empty: no values, no history)")
	mqttUser = flag.String("mqtt-user", "core-api", "broker login allowed to publish on the organization's namespace")
	mqttPass = flag.String("mqtt-password", os.Getenv("MQTT_ADMIN_PASSWORD"), "its password (or MQTT_ADMIN_PASSWORD)")
	days     = flag.Int("days", 7, "days of history")
	live     = flag.Duration("live", 90*time.Second, "how long to keep publishing live values at the end (alarms, OEE, faults)")
)

// ── REST ────────────────────────────────────────────────────────────────────

type client struct {
	token string
	org   int
}

var api = &client{}

func (c *client) do(method, path string, body interface{}) (int, interface{}) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, strings.TrimRight(*baseURL, "/")+"/api"+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.org > 0 {
		req.Header.Set("X-Organization-ID", fmt.Sprint(c.org))
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	var out interface{}
	_ = json.Unmarshal(raw, &out)
	if res.StatusCode >= 300 {
		log.Printf("  ! %s %s → %d %s", method, path, res.StatusCode, trunc(string(raw), 300))
	}
	return res.StatusCode, out
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// get returns m[k1][k2]… for maps, or nil.
func get(v interface{}, keys ...string) interface{} {
	for _, k := range keys {
		m, ok := v.(map[string]interface{})
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func num(v interface{}) int {
	f, _ := v.(float64)
	return int(f)
}

// items finds the list in a response: the response itself or its first
// array-valued field.
func items(v interface{}) []interface{} {
	if a, ok := v.([]interface{}); ok {
		return a
	}
	if m, ok := v.(map[string]interface{}); ok {
		for _, k := range []string{"items", "data", "orders", "reasons", "meters", "equipment", "zones", "assets", "recipes",
			"classes", "assessments", "ncs", "capas", "tariffs", "plans", "users", "results"} {
			if a, ok := m[k].([]interface{}); ok {
				return a
			}
		}
		for _, x := range m {
			if a, ok := x.([]interface{}); ok {
				return a
			}
		}
	}
	return nil
}

// find returns the id of the first item whose field equals value.
func find(path, field, value string) int {
	_, out := api.do("GET", path, nil)
	for _, it := range items(out) {
		if fmt.Sprint(get(it, field)) == value {
			return num(get(it, "id"))
		}
	}
	return 0
}

// ensure finds by field=value, or creates with body; returns the id.
func ensure(listPath, createPath, field, value string, body map[string]interface{}) int {
	if id := find(listPath, field, value); id > 0 {
		return id
	}
	_, out := api.do("POST", createPath, body)
	if id := num(get(out, "id")); id > 0 {
		return id
	}
	for _, k := range []string{"order", "recipe", "nc", "capa", "equipment", "zone", "asset", "assessment", "meter"} {
		if id := num(get(out, k, "id")); id > 0 {
			return id
		}
	}
	return find(listPath, field, value)
}

func login(u, p string) string {
	_, out := (&client{}).do("POST", "/auth/login", map[string]string{"username": u, "password": p})
	t, _ := get(out, "token").(string)
	if t == "" {
		log.Fatalf("login as %s failed", u)
	}
	return t
}

// ── plant model ─────────────────────────────────────────────────────────────

type tagSpec struct {
	alias, code, dataType, unit string
	machine                     string // asset name, "" = none
	// value model: base ± amp·sin(day) + noise; counter when rate > 0
	base, amp, noise, rate float64
	// good pieces: the counter of all of them less the one of the scrap (both above it in the list)
	of, less string
	id       int
	topic    string
	value    float64
}

type gwSpec struct {
	name, area, driver string
	conn               map[string]interface{}
	tags               []*tagSpec
	id                 int
}

type machineSpec struct {
	name, area, line, kind string
	id                     int
}

const (
	siteName    = "Stabilimento Reggio Emilia"
	areaProd    = "Produzione"
	areaUtility = "Utility"
	areaOffice  = "Palazzina uffici"
	lineName    = "Linea 1"
)

var machines = []*machineSpec{
	{name: "Pastorizzatore", area: areaProd, line: lineName, kind: "pasteurizer"},
	{name: "Formatrice", area: areaProd, line: lineName, kind: "press"},
	{name: "Confezionatrice", area: areaProd, line: lineName, kind: "packer"},
	{name: "UTA 01", area: areaOffice, line: "HVAC", kind: "ahu"},
}

var gateways = []*gwSpec{
	{name: "PLC Linea 1", area: areaProd, driver: "S7",
		conn: map[string]interface{}{"host": "10.10.1.10", "port": 102, "rack": 0, "slot": 1},
		tags: []*tagSpec{
			{alias: "Temperatura ingresso", code: "DB10.DBD0", dataType: "REAL", unit: "°C", machine: "Pastorizzatore", base: 6, amp: 1.5, noise: 0.3},
			{alias: "Temperatura pastorizzazione", code: "DB10.DBD4", dataType: "REAL", unit: "°C", machine: "Pastorizzatore", base: 74.5, amp: 0.8, noise: 0.25},
			{alias: "Portata latte", code: "DB10.DBD8", dataType: "REAL", unit: "m³/h", machine: "Pastorizzatore", base: 11.8, amp: 2.2, noise: 0.4},
			{alias: "Pressione omogeneizzatore", code: "DB10.DBD12", dataType: "REAL", unit: "bar", machine: "Pastorizzatore", base: 182, amp: 9, noise: 2.5},
			{alias: "Pezzi formati", code: "DB20.DBD0", dataType: "DINT", unit: "pz", machine: "Formatrice", rate: 52},
			{alias: "Scarti formatura", code: "DB20.DBD4", dataType: "DINT", unit: "pz", machine: "Formatrice", rate: 1},
			{alias: "Pezzi buoni formati", code: "DB20.DBD10", dataType: "DINT", unit: "pz", machine: "Formatrice", of: "Pezzi formati", less: "Scarti formatura"},
			{alias: "Formatrice in marcia", code: "DB20.DBX8.0", dataType: "BOOL", machine: "Formatrice", base: 1},
			{alias: "Pezzi confezionati", code: "DB30.DBD0", dataType: "DINT", unit: "pz", machine: "Confezionatrice", rate: 50},
			{alias: "Scarti confezionamento", code: "DB30.DBD4", dataType: "DINT", unit: "pz", machine: "Confezionatrice", rate: 0.8},
			{alias: "Pezzi buoni confezionati", code: "DB30.DBD14", dataType: "DINT", unit: "pz", machine: "Confezionatrice", of: "Pezzi confezionati", less: "Scarti confezionamento"},
			{alias: "Confezionatrice in marcia", code: "DB30.DBX8.0", dataType: "BOOL", machine: "Confezionatrice", base: 1},
			{alias: "Velocità confezionatrice", code: "DB30.DBD10", dataType: "REAL", unit: "pz/min", machine: "Confezionatrice", base: 52, amp: 4, noise: 1.5},
		}},
	{name: "PLC Serbatoi", area: areaProd, driver: "MODBUS_TCP",
		conn: map[string]interface{}{"transport": "tcp", "host": "10.10.1.20", "port": 502, "slave_id": 1},
		tags: []*tagSpec{
			{alias: "Livello silo latte crudo", code: "40001", dataType: "REAL", unit: "%", base: 64, amp: 22, noise: 0.6},
			{alias: "Livello serbatoio pastorizzato", code: "40003", dataType: "REAL", unit: "%", base: 48, amp: 18, noise: 0.6},
			{alias: "Temperatura cella frigo", code: "40005", dataType: "REAL", unit: "°C", base: 3.2, amp: 0.6, noise: 0.15},
		}},
	{name: "Contatori energia", area: areaUtility, driver: "MODBUS_TCP",
		conn: map[string]interface{}{"transport": "tcp", "host": "10.10.5.30", "port": 502, "slave_id": 1},
		tags: []*tagSpec{
			{alias: "Energia generale", code: "40101", dataType: "REAL", unit: "kWh", rate: 7.2},
			{alias: "Energia linea 1", code: "40103", dataType: "REAL", unit: "kWh", rate: 3.9},
			{alias: "Energia frigoriferi", code: "40105", dataType: "REAL", unit: "kWh", rate: 1.6},
			{alias: "Energia HVAC uffici", code: "40107", dataType: "REAL", unit: "kWh", rate: 0.8},
			{alias: "Potenza attiva generale", code: "40109", dataType: "REAL", unit: "kW", base: 430, amp: 90, noise: 18},
		}},
	{name: "BMS Uffici", area: areaOffice, driver: "BACNET_IP",
		conn: map[string]interface{}{"host": "10.10.8.40", "device_instance": 3001},
		tags: []*tagSpec{
			{alias: "Temperatura mandata", code: "analogInput:1", dataType: "REAL", unit: "°C", machine: "UTA 01", base: 19.5, amp: 1.2, noise: 0.2},
			{alias: "Setpoint mandata", code: "analogValue:1", dataType: "REAL", unit: "°C", machine: "UTA 01", base: 19},
			{alias: "Temperatura ripresa", code: "analogInput:2", dataType: "REAL", unit: "°C", machine: "UTA 01", base: 22.4, amp: 0.8, noise: 0.15},
			{alias: "Temperatura esterna", code: "analogInput:3", dataType: "REAL", unit: "°C", machine: "UTA 01", base: 7, amp: 4.5, noise: 0.3},
			{alias: "Temperatura miscela", code: "analogInput:4", dataType: "REAL", unit: "°C", machine: "UTA 01", base: 15, amp: 2, noise: 0.2},
			{alias: "Valvola riscaldamento", code: "analogOutput:1", dataType: "REAL", unit: "%", machine: "UTA 01", base: 38, amp: 12, noise: 2},
			{alias: "Valvola raffreddamento", code: "analogOutput:2", dataType: "REAL", unit: "%", machine: "UTA 01", base: 0},
			{alias: "Serranda aria esterna", code: "analogOutput:3", dataType: "REAL", unit: "%", machine: "UTA 01", base: 30},
			{alias: "Ventilatore mandata", code: "binaryOutput:1", dataType: "BOOL", machine: "UTA 01", base: 1},
			{alias: "Pressione differenziale filtro", code: "analogInput:5", dataType: "REAL", unit: "Pa", machine: "UTA 01", base: 140, amp: 8, noise: 3},
		}},
}

func tagByAlias(a string) *tagSpec {
	for _, g := range gateways {
		for _, t := range g.tags {
			if t.alias == a {
				return t
			}
		}
	}
	log.Fatalf("no tag %q", a)
	return nil
}

func machineByName(n string) *machineSpec {
	for _, m := range machines {
		if m.name == n {
			return m
		}
	}
	return nil
}

// ── main ────────────────────────────────────────────────────────────────────

func main() {
	flag.Parse()
	if *password == "" {
		log.Fatal("-password (or OPENEDGE_ADMIN_PASSWORD) is required")
	}
	log.SetFlags(0)
	api.token = login(*user, *password)

	log.Println("== organization, plant, users")
	org := ensure("/organizations", "/organizations", "name", *orgName, map[string]interface{}{"name": *orgName, "description": "Demo plant"})
	api.org = org
	site := ensure("/sites", "/sites", "name", siteName, map[string]interface{}{"name": siteName, "org_id": org, "timezone": "Europe/Rome"})
	areas := map[string]int{}
	for _, a := range []string{areaProd, areaUtility, areaOffice} {
		areas[a] = ensure(fmt.Sprintf("/areas?site_id=%d", site), "/areas", "name", a, map[string]interface{}{"name": a, "site_id": site})
	}
	ensure("/users", "/users", "username", *demoUser, map[string]interface{}{
		"username": *demoUser, "password": *demoPass, "role": "admin", "full_name": "Giulia Ferri", "org_id": org})
	ensure("/users", "/users", "username", "operatore", map[string]interface{}{
		"username": "operatore", "password": *demoPass, "role": "user", "full_name": "Luca Bianchi", "org_id": org})

	for _, g := range gateways {
		g.id = ensure("/gateways", "/gateways", "name", g.name, map[string]interface{}{
			"name": g.name, "area_id": areas[g.area], "driver_type": g.driver, "scan_rate_ms": 1000, "enabled": true,
			"connection_config": g.conn})
		for _, t := range g.tags {
			t.id = ensureTag(g.id, t)
		}
	}
	for _, m := range machines {
		var ids []int
		for _, g := range gateways {
			for _, t := range g.tags {
				if t.machine == m.name {
					ids = append(ids, t.id)
				}
			}
		}
		area := areas[m.area]
		m.id = ensure("/forecast/assets", "/forecast/assets", "name", m.name, map[string]interface{}{
			"name": m.name, "line": m.line, "equipment_type": m.kind, "area_id": area, "state_tag_id": nil, "tag_ids": ids})
	}
	placeTopics()
	alarms()

	var mq paho.Client
	if *mqttURL != "" {
		mq = connect()
		history(mq, org)
	} else {
		log.Println("   (no -mqtt: no values and no history)")
	}

	synoptic(site)
	mes()
	quality()
	batch()
	energy(site)
	fdd()
	otSecurity(site, areas)
	assessment(site)

	if mq != nil {
		runLive(mq, org)
	}
	log.Printf("== done: sign in as %q / %q", *demoUser, *demoPass)
}

func ensureTag(gw int, t *tagSpec) int {
	_, out := api.do("GET", fmt.Sprintf("/tags?gateway_id=%d", gw), nil)
	for _, it := range items(out) {
		if get(it, "alias") == t.alias && num(get(it, "gateway_id")) == gw {
			return num(get(it, "id"))
		}
	}
	tag := map[string]interface{}{
		"gateway_id": gw, "code": t.code, "alias": t.alias, "data_type": t.dataType, "historize": true,
		"eu_unit": t.unit, "eu_decimals": 1}
	if t.dataType == "REAL" {
		// The samples of history() are ten minutes apart. Stored on change they
		// would be ten minutes of silence and a jump, for a driver sends what
		// changes: here they are what they are, samples.
		tag["historize_mode"], tag["historize_min_interval_ms"] = "interval", 60000
	}
	_, out = api.do("POST", "/tags", tag)
	return num(get(out, "id"))
}

// placeTopics works out each tag's value topic exactly as the platform does
// (internal/topics): under its machine when it has one, else under its gateway.
func placeTopics() {
	for _, g := range gateways {
		for _, t := range g.tags {
			p := topics.Placement{OrgID: api.org, Site: siteName, Area: g.area, Gateway: g.name}
			if m := machineByName(t.machine); m != nil {
				p.Equipment = &topics.Equipment{Site: siteName, Area: m.area, Line: m.line, Name: m.name}
			}
			t.topic = p.Node().Measure(topics.Segment(t.alias))
		}
	}
}

// alarms are rules (docs/modules/CALCULATED_TAGS.md): engine-historian judges
// them on the values as they arrive, so they work without a driver. A tag's
// own thresholds (PUT /api/tags/{id}/alarms) are judged by its driver instead.
func alarms() {
	log.Println("== alarms (rules)")
	rule := func(name, alias, op string, limit float64, severity, msg string) {
		if find("/rules", "name", name) > 0 {
			return
		}
		api.do("POST", "/rules", map[string]interface{}{
			"name": name, "condition": fmt.Sprintf("t%d %s %g", tagByAlias(alias).id, op, limit), "for_ms": 5000, "enabled": true,
			"actions": []map[string]interface{}{{"type": "alarm", "tag_id": tagByAlias(alias).id, "severity": severity, "message": msg}}})
	}
	rule("Pastorizzazione sotto 72 °C", "Temperatura pastorizzazione", "<", 72, "critical", "Temperatura di pastorizzazione sotto 72 °C")
	rule("Cella frigo calda", "Temperatura cella frigo", ">", 4.5, "critical", "Cella frigo sopra 4,5 °C")
	rule("Omogeneizzatore in sovrapressione", "Pressione omogeneizzatore", ">", 200, "warning", "Pressione omogeneizzatore alta")
	rule("Serbatoio pastorizzato quasi vuoto", "Livello serbatoio pastorizzato", "<", 25, "warning", "Serbatoio pastorizzato quasi vuoto")
	rule("Picco di potenza", "Potenza attiva generale", ">", 600, "warning", "Picco di potenza sul generale")
}

// ── values ──────────────────────────────────────────────────────────────────

func connect() paho.Client {
	o := paho.NewClientOptions().AddBroker(*mqttURL).SetClientID(fmt.Sprintf("openedge-demo-seed-%d", time.Now().Unix())).
		SetUsername(*mqttUser).SetPassword(*mqttPass).SetCleanSession(true)
	c := paho.NewClient(o)
	if t := c.Connect(); !t.WaitTimeout(10*time.Second) || t.Error() != nil {
		log.Fatalf("MQTT %s: %v", *mqttURL, t.Error())
	}
	return c
}

func publish(c paho.Client, org int, t *tagSpec, v interface{}, ts time.Time, retain bool) {
	b, _ := json.Marshal(map[string]interface{}{"tag_id": t.id, "org_id": org, "v": v, "ts": ts.UnixMilli(), "q": 0})
	tok := c.Publish(t.topic, 1, retain, b)
	tok.Wait()
}

// stopped is the pause of the packaging line every night, on the plant's clock.
func stopped(ts time.Time) bool {
	h := float64(ts.Hour()) + float64(ts.Minute())/60
	return h >= 2 && h < 2.4
}

// idle says that a counter has to stand still: its machine is stopped.
func (t *tagSpec) idle(ts time.Time) bool {
	return t.machine != "" && t.dataType == "DINT" && stopped(ts)
}

// valueAt is the tag's modelled value at time ts (counters accumulate per minute).
func (t *tagSpec) valueAt(ts time.Time, rnd *rand.Rand) interface{} {
	h := float64(ts.Hour()) + float64(ts.Minute())/60
	switch {
	case t.dataType == "BOOL":
		return t.base > 0 && !stopped(ts)
	case t.of != "":
		return math.Round(tagByAlias(t.of).value) - math.Round(tagByAlias(t.less).value)
	case t.rate > 0:
		if !t.idle(ts) {
			t.value += t.rate * 10 * (0.85 + 0.3*rnd.Float64()) * (0.7 + 0.3*math.Sin(h/24*2*math.Pi))
		}
		if t.dataType == "DINT" {
			return math.Round(t.value)
		}
		return math.Round(t.value*10) / 10
	default:
		v := t.base + t.amp*math.Sin((h-9)/24*2*math.Pi) + t.noise*rnd.NormFloat64()
		return math.Round(v*100) / 100
	}
}

func history(c paho.Client, org int) {
	log.Printf("== %d days of history (10-minute samples)", *days)
	rnd := rand.New(rand.NewSource(42))
	now := time.Now().Truncate(10 * time.Minute)
	start := now.Add(-time.Duration(*days) * 24 * time.Hour)
	n := 0
	for ts := start; !ts.After(now); ts = ts.Add(10 * time.Minute) {
		for _, g := range gateways {
			for _, t := range g.tags {
				publish(c, org, t, t.valueAt(ts, rnd), ts, false)
				n++
			}
		}
	}
	log.Printf("   %d values; giving the historian time to write them", n)
	time.Sleep(time.Duration(n/1000+5) * time.Second)
}

// runLive keeps the plant moving for a while: values every two seconds,
// a few of them out of their limits so that alarms and HVAC faults show.
func runLive(c paho.Client, org int) {
	log.Printf("== live values for %s", *live)
	rnd := rand.New(rand.NewSource(7))
	for _, m := range machines {
		api.do("PUT", fmt.Sprintf("/uns/machines/%d/state", m.id), map[string]string{"state": "running"})
	}
	for _, g := range gateways { // what a driver reports while it reads its PLC
		c.Publish(fmt.Sprintf("sys/health/%d/%d", org, g.id), 1, true, "online").Wait()
	}
	override := map[string]float64{
		"Temperatura pastorizzazione":    71.4, // critical
		"Temperatura cella frigo":        4.9,  // critical
		"Pressione omogeneizzatore":      206,  // warning
		"Livello serbatoio pastorizzato": 21,   // warning
		"Pressione differenziale filtro": 285,  // info + filter fault
		"Valvola raffreddamento":         45,   // simultaneous heating and cooling
		"Valvola riscaldamento":          55,
	}
	end := time.Now().Add(*live)
	for time.Now().Before(end) {
		now := time.Now()
		for _, g := range gateways {
			for _, t := range g.tags {
				var v interface{}
				if o, ok := override[t.alias]; ok {
					v = o + 0.2*rnd.NormFloat64()
				} else if t.rate > 0 {
					if !t.idle(now) {
						t.value += t.rate / 30
					}
					v = math.Round(t.value)
				} else {
					v = t.valueAt(now, rnd)
				}
				publish(c, org, t, v, now, true)
			}
		}
		time.Sleep(2 * time.Second)
	}
	// One alarm acknowledged with a comment, as an operator would.
	_, out := api.do("GET", "/alarms/active", nil)
	for _, a := range items(out) {
		if strings.Contains(fmt.Sprint(get(a, "message")), "omogeneizzatore") {
			api.do("POST", "/alarms/ack", map[string]interface{}{"ids": []int{num(get(a, "id"))}, "comment": "Verificata la valvola, in osservazione"})
		}
	}
}
