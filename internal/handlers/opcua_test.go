package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"

	"github.com/ralph/industrial-edge-middleware/internal/dbtest"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// The connection test and the browser of the web interface, on a real server.
func TestOPCUAHandlers(t *testing.T) {
	db := dbtest.Open(t)
	t.Setenv("OPENEDGE_OUTBOUND_ALLOW", "127.0.0.1/32")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	s := server.New(server.EnableSecurity("None", ua.MessageSecurityModeNone), server.EnableAuthMode(ua.UserTokenTypeAnonymous), server.EndPoint("127.0.0.1", port))
	server.NewNodeNameSpace(s, "plant").AddNewVariableStringNode("Setpoint", int32(7))
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	if _, err := db.ExecContext(t.Context(), `INSERT INTO organizations (id, name) VALUES (81, 'Org');
		INSERT INTO sites (id, org_id, name) VALUES (81, 81, 'Site');
		INSERT INTO areas (id, site_id, name) VALUES (81, 81, 'Area');
		INSERT INTO gateways (id, area_id, name, driver_type, connection_config) VALUES (81, 81, 'Server', 'OPC_UA', '{}')`); err != nil {
		t.Fatal(err)
	}
	h := NewGatewaysHandler(db, nil, nil)
	call := func(f gin.HandlerFunc, endpoint, body string) map[string]interface{} {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), `UPDATE gateways SET connection_config = jsonb_build_object('endpoint', $1::text) WHERE id = 81`, endpoint); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
		c.Params = gin.Params{{Key: "id", Value: "81"}}
		c.Set(middleware.UserKey, jwt.MapClaims{"role": "admin", "org_id": 81.0, "username": "anna"})
		c.Set(middleware.ContextKeyOrganizationID, 81)
		f(c)
		var out map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s: %v", w.Code, w.Body, err)
		}
		return out
	}

	endpoint := fmt.Sprintf("opc.tcp://127.0.0.1:%d", port)
	if out := call(h.TestConnection, endpoint, ""); out["success"] != true || out["code"] != "opcua_session" {
		t.Errorf("the connection test: %v", out)
	}
	if out := call(h.TestConnection, "127.0.0.1", ""); out["success"] != false || out["code"] != nil || !strings.Contains(fmt.Sprint(out["message"]), "opc.tcp://192.168.1.10:4840") {
		t.Errorf("an address that is not one: %v", out)
	}
	names := func(out map[string]interface{}) string {
		var all []string
		nodes, _ := out["nodes"].([]interface{})
		for _, n := range nodes {
			all = append(all, fmt.Sprint(n.(map[string]interface{})["name"]))
		}
		return strings.Join(all, ",")
	}
	if out := call(h.BrowseNodes, endpoint, ""); !strings.Contains(names(out), "Objects") {
		t.Errorf("the root: %v", out)
	}
	if out := call(h.BrowseNodes, endpoint, `{"node_id": "ns=9;s=Nothing"}`); out["error"] == nil || names(out) != "" {
		t.Errorf("a node that is not there: %v", out)
	}
	_ = s.Close()
	if out := call(h.BrowseNodes, endpoint, ""); !strings.Contains(fmt.Sprint(out["error"]), "Failed to connect to the OPC UA server") {
		t.Errorf("a server that is not there: %v", out)
	}
}
