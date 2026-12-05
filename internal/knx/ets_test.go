package knx

import (
	"testing"
	"unicode/utf16"
)

const etsXML = `<?xml version="1.0" encoding="utf-8" standalone="yes"?>
<GroupAddress-Export xmlns="http://knx.org/xml/ga-export/01">
  <GroupRange Name="Piano terra" RangeStart="2048" RangeEnd="4095">
    <GroupRange Name="Clima" RangeStart="2304" RangeEnd="2559">
      <GroupAddress Name="Temperatura soggiorno" Address="1/1/1" DPTs="DPST-9-1" Description="Sonda parete" />
      <GroupAddress Name="Setpoint soggiorno" Address="1/1/2" DPTs="DPST-9-1" />
    </GroupRange>
    <GroupRange Name="Luci" RangeStart="2560" RangeEnd="2815">
      <GroupAddress Name="Luce cucina" Address="1/2/0" DPTs="DPST-1-1,DPST-1-8" />
      <GroupAddress Name="Scena" Address="1/2/9" DPTs="DPT-17" />
      <GroupAddress Name="Testo" Address="1/2/10" DPTs="DPST-16-0" />
    </GroupRange>
  </GroupRange>
</GroupAddress-Export>`

func TestETSXML(t *testing.T) {
	list, err := ParseETSExport([]byte(etsXML))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 5 {
		t.Fatalf("%d addresses", len(list))
	}
	e := list[0]
	if e.GA != "1/1/1" || e.Name != "Temperatura soggiorno" || e.Path != "Piano terra / Clima" || e.DPT != "9.001" ||
		e.Unit != "°C" || e.DataType != "REAL" || e.Description != "Sonda parete" {
		t.Errorf("first %+v", e)
	}
	if list[2].DPT != "1.001" || list[2].DataType != "BOOL" {
		t.Errorf("light %+v", list[2])
	}
	if list[3].DPT != "17.001" {
		t.Errorf("a main type alone takes its first subtype: %+v", list[3])
	}
	if list[4].DPT != "" || list[4].RawDPT != "DPST-16-0" {
		t.Errorf("an unsupported type is left empty: %+v", list[4])
	}
}

func TestETSCSVWithHeader(t *testing.T) {
	csv := "\"Group name\",\"Address\",\"Central\",\"Unfiltered\",\"Description\",\"DatapointType\",\"Security\"\n" +
		"\"Piano terra\",\"1/-/-\",\"\",\"\",\"\",\"\",\"Auto\"\n" +
		"\"Clima\",\"1/1/-\",\"\",\"\",\"\",\"\",\"Auto\"\n" +
		"\"Temperatura soggiorno\",\"1/1/1\",\"\",\"\",\"\",\"DPST-9-1\",\"Auto\"\n" +
		"\"Potenza\",\"1/4/1\",\"\",\"\",\"Contatore\",\"DPST-14-56\",\"Auto\"\n"
	list, err := ParseETSExport([]byte(csv))
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	if list[0].Path != "Piano terra / Clima" || list[1].DPT != "14.056" || list[1].Unit != "W" || list[1].Description != "Contatore" {
		t.Errorf("%+v", list)
	}
	// The same, UTF-16 with a byte order mark and semicolons, as some ETS
	// versions write it.
	semi := "\"Group name\";\"Address\";\"DatapointType\"\r\n\"Luce cucina\";\"1/2/0\";\"DPST-1-1\"\r\n"
	u := utf16.Encode([]rune(semi))
	raw := []byte{0xFF, 0xFE}
	for _, c := range u {
		raw = append(raw, byte(c), byte(c>>8))
	}
	list, err = ParseETSExport(raw)
	if err != nil || len(list) != 1 || list[0].GA != "1/2/0" || list[0].DPT != "1.001" {
		t.Errorf("utf-16 %+v %v", list, err)
	}
}

func TestETSCSV31(t *testing.T) {
	csv := "\"Piano terra\",\"\",\"\",\"1/-/-\",\"\",\"\",\"\",\"\",\"Auto\"\n" +
		"\"\",\"Tapparelle\",\"\",\"1/3/-\",\"\",\"\",\"\",\"\",\"Auto\"\n" +
		"\"\",\"\",\"Posizione soggiorno\",\"1/3/1\",\"\",\"\",\"\",\"DPST-5-1\",\"Auto\"\n"
	list, err := ParseETSExport([]byte(csv))
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if e := list[0]; e.Name != "Posizione soggiorno" || e.Path != "Piano terra / Tapparelle" || e.DPT != "5.001" || e.Unit != "%" {
		t.Errorf("%+v", e)
	}
}

func TestGatewayConfig(t *testing.T) {
	c, err := ParseGatewayConfig(map[string]interface{}{"gateway_ip": "192.168.1.10"})
	if err != nil || c.Mode != "tunnel" || c.Gateway != "192.168.1.10:3671" || c.WritesEnabled || !c.ReadOnStart || c.TelegramsPerS != 20 {
		t.Errorf("defaults %+v %v", c, err)
	}
	c, err = ParseGatewayConfig(map[string]interface{}{"mode": "routing", "individual_address": "1.1.200", "writes_enabled": true})
	if err != nil || c.Individual.String() != "1.1.200" || !c.WritesEnabled || c.Multicast != "224.0.23.12:3671" {
		t.Errorf("routing %+v %v", c, err)
	}
	for _, bad := range []map[string]interface{}{
		{}, {"gateway_ip": "1.2.3.4", "mode": "usb"}, {"gateway_ip": "1.2.3.4", "gateway_port": 70000.0},
		{"mode": "routing", "multicast_group": "10.0.0.1"}, {"gateway_ip": "1.2.3.4", "telegrams_per_s": 500.0},
		{"mode": "routing", "individual_address": "16.1.1"},
	} {
		if _, err := ParseGatewayConfig(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
