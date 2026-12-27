package main

import (
	"fmt"
	"log"
	"math/rand"
	"time"
)

// htmlCard is the HTML widget of the demo synoptic (docs/modules/HTML_WIDGETS.md):
// the pasteurization temperature against its legal minimum.
const htmlCard = `<!DOCTYPE html>
<html lang="it"><head><meta charset="UTF-8">
<meta name="oe-props" content="temp, portata">
<style>
html,body{margin:0;height:100%;font-family:"Sofia Sans","Segoe UI",system-ui,sans-serif;background:#fff;color:#1b2428}
.w{padding:16px 20px;display:flex;flex-direction:column;gap:10px;height:100%;box-sizing:border-box;border:1px solid #cfd4d3;border-radius:2px}
h2{margin:0;font-size:16px;font-weight:600}
.v{font-size:56px;font-weight:600;line-height:1;font-variant-numeric:tabular-nums}.u{font-size:22px;color:#545f64;margin-left:6px}
.bar{height:12px;background:#e8ebea;position:relative}.bar>i{display:block;height:100%;background:#5c95bc;transition:width .6s}
.bar::after{content:"";position:absolute;left:60%;top:-4px;bottom:-4px;width:2px;background:#d82018}
.row{display:flex;justify-content:space-between;font-size:14px;color:#545f64}.bad .v{color:#b51f16}.bad .bar>i{background:#d82018}
</style></head><body><div class="w" id="w">
<h2>Pastorizzazione HTST</h2>
<div><span class="v" id="t">--</span><span class="u">°C</span></div>
<div class="bar"><i id="b" style="width:0"></i></div>
<div class="row"><span>Minimo di legge 72 °C</span><span id="p">-- m³/h</span></div>
</div><script>
function render(){var t=Number(cwidget.temp||0),p=Number(cwidget.portata||0);
document.getElementById('t').textContent=t.toFixed(1);document.getElementById('p').textContent=p.toFixed(1)+' m³/h';
document.getElementById('b').style.width=Math.max(0,Math.min(100,(t-60)/20*100))+'%';
document.getElementById('w').className='w'+(t<72?' bad':'');}
function bind(){if(typeof cwidget==='undefined'||!cwidget){setTimeout(bind,200);return;}
cwidget.on('temp',render);cwidget.on('portata',render);render();}
bind();
</script></body></html>`

func synoptic(site int) {
	log.Println("== synoptic")
	const name = "Linea 1, ricevimento e pastorizzazione"
	if find("/synoptics", "name", name) > 0 {
		return
	}
	id := func(a string) int { return tagByAlias(a).id }
	n := 0
	w := func(typ string, x, y, wd, ht int, label string, tag int, cfg map[string]interface{}) map[string]interface{} {
		n++
		var t interface{}
		if tag > 0 {
			t = tag
		}
		if cfg == nil {
			cfg = map[string]interface{}{}
		}
		return map[string]interface{}{"id": fmt.Sprintf("w%d", n), "type": typ, "x": x, "y": y, "w": wd, "h": ht, "tagId": t, "label": label, "config": cfg}
	}
	layout := []map[string]interface{}{
		w("label", 40, 24, 700, 44, "Linea 1, ricevimento e pastorizzazione", 0, map[string]interface{}{"fontSize": 28, "bold": true, "textAlign": "left"}),
		w("clock", 1110, 24, 130, 56, "", 0, nil),
		w("silo", 60, 120, 130, 260, "Silo latte crudo", id("Livello silo latte crudo"), map[string]interface{}{"min": 0, "max": 100, "showPercentage": true}),
		w("pipe", 190, 330, 120, 18, "", 0, map[string]interface{}{"strokeWidth": 100}),
		w("pump", 310, 300, 80, 80, "P1", id("Formatrice in marcia"), map[string]interface{}{"showStatus": true}),
		w("pipe", 390, 330, 110, 18, "", 0, map[string]interface{}{"strokeWidth": 100}),
		w("valve", 500, 302, 70, 70, "V1", 0, nil),
		w("pipe", 570, 330, 120, 18, "", 0, map[string]interface{}{"strokeWidth": 100}),
		w("tank", 690, 140, 140, 240, "Serbatoio pastorizzato", id("Livello serbatoio pastorizzato"), map[string]interface{}{"min": 0, "max": 100, "showPercentage": true}),
		w("gauge", 60, 430, 190, 190, "Ingresso", id("Temperatura ingresso"), map[string]interface{}{"unit": "°C", "min": 0, "max": 20}),
		w("gauge", 280, 430, 190, 190, "Omogeneizzatore", id("Pressione omogeneizzatore"), map[string]interface{}{"unit": "bar", "min": 0, "max": 250}),
		w("value", 500, 450, 170, 70, "Portata", id("Portata latte"), map[string]interface{}{"unit": "m³/h", "decimals": 1}),
		w("value", 500, 540, 170, 70, "Cella frigo", id("Temperatura cella frigo"), map[string]interface{}{"unit": "°C", "decimals": 1}),
		w("html", 880, 140, 360, 240, "Pastorizzazione", 0, map[string]interface{}{
			"htmlSource": htmlCard,
			"bindings": []map[string]interface{}{
				{"prop": "temp", "tagId": id("Temperatura pastorizzazione")},
				{"prop": "portata", "tagId": id("Portata latte")}}}),
		w("bargraph", 880, 450, 360, 44, "Velocità confezionatrice", id("Velocità confezionatrice"), map[string]interface{}{"unit": "pz/min", "min": 0, "max": 80}),
		w("value", 880, 520, 170, 70, "Pezzi confezionati", id("Pezzi confezionati"), map[string]interface{}{"decimals": 0}),
		w("value", 1070, 520, 170, 70, "Scarti", id("Scarti confezionamento"), map[string]interface{}{"decimals": 0}),
	}
	api.do("POST", "/synoptics", map[string]interface{}{"name": name, "site_id": site, "description": "Ricevimento latte, pastorizzazione e stoccaggio",
		"background_color": "#D9DEDD", "canvas_w": 1280, "canvas_h": 660, "layout": layout})
}

func mes() {
	log.Println("== MES: orders, routing, schedule, downtime")
	form, pack := machineByName("Formatrice").id, machineByName("Confezionatrice").id
	if _, r := api.do("GET", "/downtime/reasons", nil); len(items(r)) == 0 {
		api.do("POST", "/downtime/reasons/seed", map[string]interface{}{})
	}
	api.do("PUT", "/downtime/detectors", map[string]interface{}{"asset_id": pack, "source": "state", "min_seconds": 60})
	for _, m := range []int{form, pack} {
		api.do("PUT", fmt.Sprintf("/scheduling/resources/%d", m), map[string]interface{}{"calendar": "24x7"})
	}
	now := time.Now().UTC()
	type ord struct {
		code, item string
		qty        int
		due        time.Duration
		prio       int
		routing    bool
	}
	orders := []ord{
		{"OP-2026-1041", "Mozzarella 125 g", 24000, 10 * time.Hour, 2, false},
		{"OP-2026-1042", "Bocconcini 250 g", 16000, 20 * time.Hour, 3, true},
		{"OP-2026-1043", "Ricotta 250 g", 10000, 28 * time.Hour, 1, false},
		{"OP-2026-1044", "Stracchino 200 g", 12000, 36 * time.Hour, 4, true},
		{"OP-2026-1045", "Mozzarella 125 g", 18000, 46 * time.Hour, 5, true},
		{"OP-2026-1046", "Burrata 100 g", 6000, 54 * time.Hour, 2, false},
	}
	first := 0
	for i, o := range orders {
		body := map[string]interface{}{"code": o.code, "item": o.item, "quantity": o.qty}
		if o.routing {
			body["routing"] = []map[string]interface{}{
				{"step": 10, "operation": "Formatura", "asset_id": form, "setup_s": 1200, "run_s": 1.1},
				{"step": 20, "operation": "Confezionamento", "asset_id": pack, "setup_s": 600, "run_s": 1.2}}
		} else {
			body["asset_id"] = pack
			body["ideal_cycle_s"] = 1.1
			body["total_tag_id"] = tagByAlias("Pezzi confezionati").id
			body["scrap_tag_id"] = tagByAlias("Scarti confezionamento").id
		}
		if find("/production-orders?q="+o.code, "code", o.code) > 0 {
			continue
		}
		_, out := api.do("POST", "/production-orders", body)
		id := num(get(out, "id"))
		if id == 0 {
			continue
		}
		if i == 0 {
			first = id
		}
		api.do("PUT", fmt.Sprintf("/scheduling/orders/%d", id), map[string]interface{}{
			"priority": o.prio, "due_at": now.Add(o.due).Format(time.RFC3339)})
		api.do("POST", fmt.Sprintf("/production-orders/%d/actions", id), map[string]string{"action": "release"})
	}
	if first > 0 {
		api.do("POST", fmt.Sprintf("/production-orders/%d/actions", first), map[string]string{"action": "start"})
	}
	for _, s := range [][3]string{{"Mattino", "06:00", "14:00"}, {"Pomeriggio", "14:00", "22:00"}, {"Notte", "22:00", "06:00"}} {
		ensure("/shifts", "/shifts", "name", s[0], map[string]interface{}{
			"name": s[0], "start_time": s[1], "end_time": s[2], "weekdays": []int{1, 2, 3, 4, 5, 6, 0}, "active": true})
	}
	prod := 0
	_, areaList := api.do("GET", "/areas", nil)
	for _, it := range items(areaList) {
		if get(it, "name") == areaProd {
			prod = num(get(it, "id"))
		}
	}
	for _, p := range [][4]string{{"Formatrice", "Pezzi formati", "Formatrice in marcia", "Pezzi buoni formati"}, {"Confezionatrice", "Pezzi confezionati", "Confezionatrice in marcia", "Pezzi buoni confezionati"}} {
		body := map[string]interface{}{"name": p[0], "produced_tag_id": tagByAlias(p[1]).id, "run_time_tag_id": tagByAlias(p[2]).id, "good_tag_id": tagByAlias(p[3]).id,
			"target_pieces_per_hour": 3300, "window_minutes": 60, "target_oee": 85, "enabled": true, "respect_shifts": false,
			"respect_maintenance": true}
		if prod > 0 {
			body["area_id"] = prod
		}
		ensure("/oee/profiles", "/oee/profiles", "name", p[0], body)
	}
	_, out := api.do("GET", "/scheduling/plans", nil)
	if len(items(out)) == 0 {
		api.do("POST", "/scheduling/plans", map[string]interface{}{"name": "Piano settimana", "rule": "edd", "direction": "forward"})
		if pid := find("/scheduling/plans", "name", "Piano settimana"); pid > 0 {
			api.do("POST", fmt.Sprintf("/scheduling/plans/%d/publish", pid), map[string]interface{}{})
		}
	}
}

func quality() {
	log.Println("== quality: non-conformities and CAPA")
	pack := machineByName("Confezionatrice").id
	api.do("POST", "/nc/defects/seed", map[string]interface{}{})
	for _, d := range [][4]string{{"SALD", "Saldatura film aperta", "machine", "major"}, {"PESO", "Peso sotto il nominale", "machine", "major"},
		{"FORMA", "Forma irregolare", "method", "minor"}} {
		ensure("/nc/defects", "/nc/defects", "code", d[0], map[string]interface{}{"code": d[0], "name": d[1], "category": d[2], "severity": d[3], "active": true})
	}
	ncs := []map[string]interface{}{
		{"title": "Saldatura film difettosa", "asset_id": pack, "defects": []map[string]interface{}{{"code": "SALD", "qty": 140}}, "qty_affected": 140, "unit_cost": 0.35},
		{"title": "Peso sotto il nominale", "asset_id": pack, "defects": []map[string]interface{}{{"code": "PESO", "qty": 62}}, "qty_affected": 62, "unit_cost": 0.42},
		{"title": "Etichetta lotto illeggibile", "asset_id": pack, "defects": []map[string]interface{}{{"code": "ETI", "qty": 300}}, "qty_affected": 300, "unit_cost": 0.05},
		{"title": "Forma irregolare", "asset_id": machineByName("Formatrice").id, "defects": []map[string]interface{}{{"code": "FORMA", "qty": 85}}, "qty_affected": 85, "unit_cost": 0.3},
	}
	var ids []int
	for _, nc := range ncs {
		id := ensure("/nc", "/nc", "title", nc["title"].(string), nc)
		if id > 0 { // quantities and cost are the investigation's, set after opening
			api.do("PUT", fmt.Sprintf("/nc/%d", id), map[string]interface{}{"qty_affected": nc["qty_affected"], "unit_cost": nc["unit_cost"], "defects": nc["defects"]})
			api.do("PUT", fmt.Sprintf("/nc/%d/disposition", id), map[string]interface{}{
				"lines": []map[string]interface{}{{"decision": "scrap", "qty": nc["qty_affected"]}}, "note": "Scarto del materiale coinvolto"})
		}
		ids = append(ids, id)
	}
	if len(ids) > 0 && ids[0] > 0 {
		ensure("/capa", "/capa", "title", "Saldature del film sulla confezionatrice", map[string]interface{}{
			"title": "Saldature del film sulla confezionatrice", "nc_ids": []int{ids[0]},
			"problem": "Saldature aperte su più lotti di Mozzarella 125 g", "team": []string{"Giulia Ferri", "Luca Bianchi"}})
	}
}

func batch() {
	log.Println("== batch: equipment class and master recipe")
	px := machineByName("Pastorizzatore").id
	cls := ensure("/batch-equipment/classes", "/batch-equipment/classes", "name", "Pastorizzatore HTST", map[string]interface{}{
		"name": "Pastorizzatore HTST", "tag_keys": []string{"temp", "portata", "pressione"},
		"units": []map[string]interface{}{{"asset_id": px, "tags": map[string]int{
			"temp": tagByAlias("Temperatura pastorizzazione").id, "portata": tagByAlias("Portata latte").id,
			"pressione": tagByAlias("Pressione omogeneizzatore").id}}}})
	if find("/batch-recipes", "code", "MOZ-125") > 0 {
		return
	}
	_, out := api.do("POST", "/batch-recipes", map[string]interface{}{"code": "MOZ-125", "name": "Mozzarella fior di latte", "product": "Mozzarella 125 g", "batch_size": 2000, "uom": "kg"})
	rcp := num(get(out, "id"))
	if rcp == 0 {
		rcp = num(get(out, "recipe", "id"))
	}
	proc := map[string]interface{}{
		"formula": []map[string]interface{}{
			{"key": "temp", "name": "Temperatura di pastorizzazione", "unit": "°C", "type": "number", "default": "74", "min": 72, "max": 78},
			{"key": "mant_s", "name": "Mantenimento", "unit": "s", "type": "number", "default": "15", "min": 15, "max": 40},
			{"key": "coag", "name": "Coagulazione", "unit": "min", "type": "number", "default": "35", "min": 25, "max": 50}},
		"materials": []map[string]interface{}{
			{"key": "latte", "name": "Latte crudo", "article": "ART-LATTE", "direction": "input", "quantity": 2000, "uom": "kg", "phase": "carico", "tolerance_pct": 2},
			{"key": "caglio", "name": "Caglio", "article": "ART-CAGLIO", "direction": "input", "quantity": 0.6, "uom": "kg", "phase": "coagulazione"},
			{"key": "mozzarella", "name": "Mozzarella 125 g", "article": "ART-MOZ125", "direction": "output", "quantity": 260, "uom": "kg"}},
		"unit_procedures": []map[string]interface{}{{"key": "past", "name": "Pastorizzazione e caseificazione", "equipment_class_id": cls,
			"operations": []map[string]interface{}{
				{"key": "prep", "name": "Preparazione", "phases": []map[string]interface{}{
					{"key": "carico", "name": "Carico latte", "complete": map[string]interface{}{"mode": "confirm", "prompt": "Carica il latte e registra acidità"},
						"record": []map[string]interface{}{{"key": "sh", "name": "Acidità °SH", "min": 3, "max": 4.5, "required": true}}},
					{"key": "pastorizza", "name": "Pastorizzazione", "parameters": []map[string]interface{}{{"tag": "temp", "value": "=temp"}},
						"complete": map[string]interface{}{"mode": "timer", "seconds_param": "mant_s"}}}},
				{"key": "cas", "name": "Caseificazione", "phases": []map[string]interface{}{
					{"key": "coagulazione", "name": "Coagulazione", "complete": map[string]interface{}{"mode": "confirm", "prompt": "Verifica la cagliata"}},
					{"key": "filatura", "name": "Filatura", "complete": map[string]interface{}{"mode": "confirm", "prompt": "Filatura completata"}}}}}}},
	}
	if rcp > 0 {
		api.do("PUT", fmt.Sprintf("/batch-recipes/%d/versions/1", rcp), map[string]interface{}{"procedure": proc, "notes": "Prima stesura"})
		api.do("POST", fmt.Sprintf("/batch-recipes/%d/versions/1/actions", rcp), map[string]string{"action": "submit"})
	}
}

func energy(site int) {
	log.Println("== energy: tariff, meter tree, backfill")
	ensure("/energy/tariffs", "/energy/tariffs", "name", "Fornitura 2026", map[string]interface{}{
		"name": "Fornitura 2026", "carrier": "electricity", "calendar": "it-arera-f123",
		"prices": map[string]float64{"F1": 0.21, "F2": 0.18, "F3": 0.15}, "fixed_per_unit": 0.012})
	main := ensure("/energy/meters", "/energy/meters", "name", "Generale", map[string]interface{}{
		"name": "Generale", "site_id": site, "tag_id": tagByAlias("Energia generale").id, "cost_center": "Stabilimento"})
	for _, m := range [][3]string{{"Linea 1", "Energia linea 1", "Produzione"}, {"Frigoriferi", "Energia frigoriferi", "Produzione"},
		{"HVAC uffici", "Energia HVAC uffici", "Servizi"}} {
		ensure("/energy/meters", "/energy/meters", "name", m[0], map[string]interface{}{
			"name": m[0], "site_id": site, "parent_id": main, "tag_id": tagByAlias(m[1]).id, "cost_center": m[2]})
	}
	api.do("POST", "/energy/backfill", map[string]interface{}{
		"from": time.Now().UTC().Add(-time.Duration(*days) * 24 * time.Hour).Format("2006-01-02"), "to": time.Now().UTC().Format("2006-01-02")})
}

func fdd() {
	log.Println("== buildings: air handling unit under fault detection")
	api.do("PUT", "/fdd/settings", map[string]interface{}{"price_eur_kwh": 0.22, "currency": "EUR", "learning_enabled": false, "learning_days": 14})
	if find("/fdd/equipment", "name", "UTA 01") > 0 {
		return
	}
	r := func(a string) int { return tagByAlias(a).id }
	rules := map[string]interface{}{}
	for _, k := range []string{"simultaneous_heat_cool", "ahu_filter_dp_high", "ahu_supply_temp_deviation", "fan_outside_schedule"} {
		rules[k] = map[string]interface{}{"for_s": 20}
	}
	api.do("POST", "/fdd/equipment", map[string]interface{}{
		"name": "UTA 01", "template": "ahu", "asset_id": machineByName("UTA 01").id, "nominal_kw": 45, "fan_kw": 7.5, "learning": false,
		"roles": map[string]int{
			"supply_fan": r("Ventilatore mandata"), "supply_temp": r("Temperatura mandata"), "supply_temp_sp": r("Setpoint mandata"),
			"return_temp": r("Temperatura ripresa"), "outdoor_temp": r("Temperatura esterna"), "mixed_temp": r("Temperatura miscela"),
			"heating_valve": r("Valvola riscaldamento"), "cooling_valve": r("Valvola raffreddamento"),
			"outdoor_damper": r("Serranda aria esterna"), "filter_dp": r("Pressione differenziale filtro")},
		"rules": rules})
}

func otSecurity(site int, areas map[string]int) {
	log.Println("== OT security: inventory, zones and conduits")
	api.do("POST", "/ot-assets/sync", map[string]interface{}{})
	type a struct {
		name, role, vendor, model, fw, ip string
		crit                              int
		protos                            []string
	}
	extra := []a{
		{"HMI Linea 1", "hmi", "Siemens", "SIMATIC TP1200 Comfort", "17.0.0", "10.10.1.50", 4, []string{"s7comm"}},
		{"SCADA server", "scada_server", "Dell", "PowerEdge R450", "", "10.10.2.10", 5, []string{"opcua", "mqtt"}},
		{"Workstation di ingegneria", "engineering_workstation", "HP", "Z4 G5", "", "10.10.2.21", 4, []string{"s7comm", "modbus"}},
		{"Switch di cella", "switch", "Hirschmann", "RS20", "09.1.04", "10.10.1.2", 4, nil},
		{"Firewall OT", "firewall", "Fortinet", "FortiGate 60F", "7.2.8", "10.10.0.1", 5, nil},
		{"Controller BMS", "controller", "Honeywell", "WEBs-N4", "4.12", "10.10.8.41", 3, []string{"bacnet"}},
	}
	for _, x := range extra {
		ip := x.ip
		ensure("/ot-assets", "/ot-assets", "name", x.name, map[string]interface{}{
			"name": x.name, "role": x.role, "vendor": x.vendor, "model": x.model, "firmware_version": x.fw, "ip": ip,
			"criticality": x.crit, "protocols": x.protos, "site_id": site})
	}
	zone := func(name, desc, color string, sl int, area *int, x, y float64) int {
		return ensure("/ot-zones", "/ot-zones", "name", name, map[string]interface{}{
			"name": name, "description": desc, "sl_target": sl, "site_id": site, "area_id": area, "color": color,
			"layout": map[string]float64{"x": x, "y": y, "w": 270, "h": 190}})
	}
	prod, office := areas[areaProd], areas[areaOffice]
	zDMZ := zone("DMZ industriale", "Server SCADA e historian", "#6366f1", 3, nil, 320, 20)
	zCtrl := zone("Rete di controllo", "HMI, workstation di ingegneria", "#0ea5e9", 3, nil, 10, 270)
	zCell := zone("Cella Linea 1", "PLC e periferia della linea 1", "#22c55e", 2, &prod, 320, 270)
	zBMS := zone("Building automation", "BMS e UTA della palazzina", "#f59e0b", 1, &office, 630, 270)
	_, out := api.do("GET", "/ot-assets", nil)
	byZone := map[int][]int{}
	for _, it := range items(out) {
		n, role := fmt.Sprint(get(it, "name")), fmt.Sprint(get(it, "role"))
		id := num(get(it, "id"))
		switch {
		case n == "SCADA server" || n == "Firewall OT":
			byZone[zDMZ] = append(byZone[zDMZ], id)
		case n == "HMI Linea 1" || n == "Workstation di ingegneria":
			byZone[zCtrl] = append(byZone[zCtrl], id)
		case n == "Controller BMS" || n == "BMS Uffici":
			byZone[zBMS] = append(byZone[zBMS], id)
		case role == "plc" || n == "Switch di cella" || role == "gateway" || role == "meter":
			byZone[zCell] = append(byZone[zCell], id)
		default:
			byZone[zCell] = append(byZone[zCell], id)
		}
	}
	for z, ids := range byZone {
		if z > 0 {
			api.do("POST", "/ot-zones/assets", map[string]interface{}{"asset_ids": ids, "zone_id": z})
		}
	}
	_, cs := api.do("GET", "/ot-zones/conduits", nil)
	if len(items(cs)) == 0 {
		for _, c := range [][2]int{{zDMZ, zCtrl}, {zCtrl, zCell}, {zDMZ, zBMS}} {
			api.do("POST", "/ot-zones/conduits", map[string]interface{}{"zone_a": c[0], "zone_b": c[1]})
		}
	}
}

func assessment(site int) {
	log.Println("== OT security assessment (NIS2 + quick check)")
	const title = "Assessment NIS2, Stabilimento Reggio Emilia"
	id := find("/assessments", "title", title)
	if id == 0 {
		_, out := api.do("POST", "/assessments", map[string]interface{}{
			"title": title, "frameworks": []string{"nis2", "quickcheck"}, "language": "it",
			"scope": map[string]interface{}{"site_ids": []int{site}, "lines": []string{lineName}, "description": "Perimetro OT dello stabilimento"}})
		id = num(get(out, "id"))
	}
	if id == 0 {
		return
	}
	_, iv := api.do("GET", fmt.Sprintf("/assessments/%d/interview", id), nil)
	rnd := rand.New(rand.NewSource(3))
	var answers []map[string]interface{}
	fws, _ := get(iv, "frameworks").([]interface{})
	for _, f := range fws {
		key := fmt.Sprint(get(f, "key"))
		qs, _ := get(f, "questions").([]interface{})
		for i, q := range qs {
			if i%7 == 6 { // a few left open, as in a real interview
				continue
			}
			ans := map[string]interface{}{"framework": key, "question_id": get(q, "id")}
			if get(q, "answer") == "maturity" {
				ans["maturity"] = 1 + rnd.Intn(4)
			} else {
				ans["value"] = []string{"yes", "yes", "partial", "partial", "no"}[rnd.Intn(5)]
			}
			answers = append(answers, ans)
		}
	}
	if len(answers) > 0 {
		api.do("PUT", fmt.Sprintf("/assessments/%d/answers", id), map[string]interface{}{"answers": answers})
	}
}
