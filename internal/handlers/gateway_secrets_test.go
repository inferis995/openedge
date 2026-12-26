package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/edgesync"
	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// A device's password is encrypted in the database from the form to the copy,
// with a key of its gateway's, and who uses it reads it.
//
//nolint:gocyclo // one password, step by step
func TestTheDevicesPasswordInTheDatabase(t *testing.T) {
	conn := plantDB(t)
	t.Setenv("ENCRYPTION_KEY", testKey)
	h := NewGatewaysHandler(conn, nil, nil)
	call := api("admin", 101, func(r gin.IRoutes) {
		gatewayAPI(h)(r)
		r.POST("/gateways/:id/test", h.TestConnection)
		r.POST("/gateways/:id/browse", h.BrowseNodes)
	})
	stored := func(id interface{}) (text, plain string) {
		t.Helper()
		var c models.ConnectionConfig
		if err := conn.QueryRowContext(t.Context(), `SELECT connection_config FROM gateways WHERE id = $1`, id).Scan(&c); err != nil {
			t.Fatal(err)
		}
		text, _ = c["password"].(string)
		plain, err := crypto.OpenWith(crypto.GatewayKey(int(id.(float64))), text)
		if err != nil {
			plain = err.Error()
		}
		if !crypto.Sealed(text) {
			t.Errorf("gateway %v has its password in the clear", id)
		}
		return text, plain
	}
	want := func(id interface{}, password string) string {
		t.Helper()
		text, plain := stored(id)
		if plain != password {
			t.Errorf("gateway %v has the password %q, want %q", id, plain, password)
		}
		return text
	}

	code, g := call("POST", "/gateways", `{"area_id":101,"name":"UA","driver_type":"OPC_UA","connection_config":{"endpoint":"opc.tcp://127.0.0.1:1",
		"auth_mode":"Username","username":"oe","password":"s3cret"}}`)
	if code != 201 || g["connection_config"].(map[string]interface{})["password"] != models.SecretMask {
		t.Fatalf("%d %v", code, g)
	}
	id := g["id"]
	path := fmt.Sprintf("/gateways/%v", id)
	first := want(id, "s3cret")
	// Another address, with the password as the form was given it.
	if code, g = call("PUT", path, `{"connection_config":{"endpoint":"opc.tcp://127.0.0.1:2","auth_mode":"Username","username":"oe","password":"`+models.SecretMask+`"}}`); code != 200 {
		t.Fatalf("%d %v", code, g)
	}
	if again := want(id, "s3cret"); again != first {
		t.Error("the same password became another text: the driver connects again for nothing")
	}
	if code, g = call("POST", path+"/copy", `{"name":"Copy"}`); code != 201 {
		t.Fatalf("%d %v", code, g)
	}
	if want(g["id"], "s3cret") == first {
		t.Error("the copy has the original's encrypted text, that its driver cannot read")
	}
	if code, g = call("PUT", path, `{"connection_config":{"endpoint":"opc.tcp://127.0.0.1:2","auth_mode":"Username","username":"oe","password":"new"}}`); code != 200 {
		t.Fatalf("%d %v", code, g)
	}
	want(id, "new")
	var box edgesync.Config
	if err := NewEdgeConfigHandler(conn).loadTree(t.Context(), 101, &box); err != nil {
		t.Fatal(err)
	}
	sent := ""
	for i := range box.Gateways {
		if box.Gateways[i].ID == int(id.(float64)) {
			sent, _ = box.Gateways[i].ConnectionConfig["password"].(string)
		}
	}
	if sent != "new" {
		t.Errorf("a box is given the password %q", sent)
	}
	if _, g = call("POST", path+"/test", ""); strings.Contains(fmt.Sprint(g), "ENCRYPTION_KEY") {
		t.Errorf("the connection test does not read the password: %v", g)
	}

	// The key is another: nothing asks the device with a wrong password, and
	// the rest of the settings can still be changed.
	t.Setenv("ENCRYPTION_KEY", anotherKey)
	for _, action := range []string{"/test", "/browse"} {
		if _, g = call("POST", path+action, ""); !strings.Contains(fmt.Sprint(g), "enter it again") {
			t.Errorf("%s: %v", action, g)
		}
	}
	if code, g = call("POST", path+"/copy", `{"name":"Copy 2"}`); code != 400 || !strings.Contains(fmt.Sprint(g), "enter it again") {
		t.Errorf("a copy of a password that cannot be read: %d %v", code, g)
	}
	if code, g = call("POST", path+"/copy", `{"name":"Copy 2","connection_config":{"password":"other"}}`); code != 201 {
		t.Errorf("a copy with a password of its own: %d %v", code, g)
	} else {
		want(g["id"], "other")
	}
	if code, g = call("PUT", path, `{"name":"UA 2","connection_config":{"endpoint":"opc.tcp://127.0.0.1:3","auth_mode":"Username","username":"oe","password":"`+models.SecretMask+`"}}`); code != 200 {
		t.Errorf("%d %v", code, g)
	}
	if code, g = call("PUT", path, `{"connection_config":{"endpoint":"opc.tcp://127.0.0.1:3","auth_mode":"Username","username":"oe","password":"entered again"}}`); code != 200 {
		t.Errorf("%d %v", code, g)
	}
	want(id, "entered again")
}
