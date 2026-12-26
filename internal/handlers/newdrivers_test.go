package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDescribeSNMPObjects(t *testing.T) {
	objs := []SNMPObject{
		{OID: "1.3.6.1.2.1.33.1.2.5.0", Type: "INTEGER", Value: "2724", Preset: "ups"},
		{OID: "1.3.6.1.2.1.2.2.1.2.1", Type: "OCTET STRING", Value: "eth0", Preset: "interfaces"},
		{OID: "1.3.6.1.2.1.2.2.1.10.1", Type: "Counter32", Value: "5", Preset: "interfaces"},
		{OID: "1.3.6.1.2.1.99.1.1.1.1.2", Type: "INTEGER", Value: "4", Preset: "entity_sensor"},
		{OID: "1.3.6.1.2.1.99.1.1.1.2.2", Type: "INTEGER", Value: "8", Preset: "entity_sensor"},
		{OID: "1.3.6.1.2.1.99.1.1.1.3.2", Type: "INTEGER", Value: "0", Preset: "entity_sensor"},
		{OID: "1.3.6.1.2.1.99.1.1.1.4.2", Type: "INTEGER", Value: "272400", Preset: "entity_sensor"},
		{OID: "1.3.6.1.2.1.47.1.1.1.1.7.2", Type: "OCTET STRING", Value: "Battery string", Preset: "entity_sensor"},
		{OID: "1.3.6.1.4.1.9.9.1.0", Type: "OCTET STRING", Value: "12.5", Preset: "custom"},
	}
	describeSNMPObjects(objs)
	want := []struct{ code, alias, dt, unit string }{
		{"1.3.6.1.2.1.33.1.2.5.0*0.1", "upsBatteryVoltage", "REAL", "V"},
		{"1.3.6.1.2.1.2.2.1.2.1", "eth0 ifDescr", "STRING", ""},
		{"1.3.6.1.2.1.2.2.1.10.1", "eth0 ifInOctets", "UDINT", "B"},
	}
	for i, w := range want {
		if o := objs[i]; o.Code != w.code || o.Alias != w.alias || o.DataType != w.dt || o.Unit != w.unit {
			t.Errorf("%d: %+v", i, o)
		}
	}
	if s := objs[6]; s.Code != "1.3.6.1.2.1.99.1.1.1.4.2*0.001" || s.Alias != "Battery string" || s.Unit != "V" {
		t.Errorf("sensor: %+v", s)
	}
	if c := objs[8]; c.DataType != "REAL" || c.Alias != "1.3.6.1.4.1.9.9.1.0" {
		t.Errorf("unknown: %+v", c)
	}
}

func TestENIPKey(t *testing.T) {
	if enipKey("Program:Main.Counter:INT") != enipKey("Program:Main.Counter") {
		t.Error("the type makes another tag")
	}
	if enipKey("Status.5") == enipKey("Status") {
		t.Error("a bit is the same tag as its integer")
	}
}

// A meter's key is never stored in the clear: without ENCRYPTION_KEY the
// answer is 409, whatever the request.
func TestWMBusKeyNeedsEncryptionKey(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "")
	gin.SetMode(gin.TestMode)
	h := NewWMBusHandler(nil, nil)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(context.Background(), http.MethodPut, "/api/gateways/1/wmbus/meters/12345678/key", strings.NewReader(`{"key":"000102030405060708090A0B0C0D0E0F"}`))
	c.Params = gin.Params{{Key: "id", Value: "1"}, {Key: "meter", Value: "12345678"}}
	h.SetKey(c)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "ENCRYPTION_KEY") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}
