package mqtt

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// The broker keeps its logins and roles in a file of its own
// (dynamic-security.json). The database keeps them too, and the file can be
// lost or be another one — a new volume after a disaster, the standby server's
// broker after a failover — so the file is treated as a copy: whatever the
// database has and the broker has not is created again. See
// handlers.MQTTRoleReconciler, which decides when.
//
// It can also be an older copy of itself, with a password that was changed
// since because it had leaked. The plugin does not show passwords, and setting
// one disconnects its login. So every login and every role carries, in its
// description on the broker, a mark of what it was last set from (marked):
// what is there is compared with what should be, and only what differs is set.

// BrokerState is what the broker's dynamic security holds.
type BrokerState struct {
	Clients map[string]BrokerClient
	// Roles are the marks of the roles by name, empty when not asked for.
	Roles map[string]string
}

const markPrefix = "OpenEdge "

func passwordMark(username, password string) string {
	return markPrefix + crypto.Mark("mqtt login", username, password)
}

func roleMark(acls []map[string]interface{}) string {
	b, _ := json.Marshal(acls) // maps: the keys are in order
	return markPrefix + crypto.Mark("mqtt role", string(b))
}

// marked adds the marks to the commands that set a password or a role.
func marked(commands []map[string]interface{}) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(commands)+1)
	for _, c := range commands {
		user, _ := c["username"].(string)
		pass, _ := c["password"].(string)
		out = append(out, c)
		switch c["command"] {
		case "createRole", "modifyRole":
			if acls, ok := c["acls"].([]map[string]interface{}); ok {
				c["textdescription"] = roleMark(acls)
			}
		case "createClient":
			c["textdescription"] = passwordMark(user, pass)
		case "setClientPassword": // takes no description
			out = append(out, map[string]interface{}{"command": "modifyClient", "username": user, "textdescription": passwordMark(user, pass)})
		}
	}
	return out
}

// State reads the broker's logins and roles, and with marks what the roles
// were set from: a long answer, with every grant in it.
func (d *DynsecClient) State(marks bool) (BrokerState, error) {
	d.cmdMu.Lock()
	defer d.cmdMu.Unlock()
	st := BrokerState{Clients: map[string]BrokerClient{}, Roles: map[string]string{}}
	resp, err := d.exchange([]map[string]interface{}{{"command": "listClients", "verbose": true}}, newCorrID())
	if err != nil {
		return st, err
	}
	clients, err := brokerClients(resp)
	if err != nil {
		return st, err
	}
	for _, c := range clients {
		st.Clients[c.Username] = c
	}
	if resp, err = d.exchange([]map[string]interface{}{{"command": "listRoles", "verbose": marks}}, newCorrID()); err != nil {
		return st, err
	}
	for _, r := range resp.Responses {
		if r.Error != "" {
			return st, fmt.Errorf("dynsec %s: %s", r.Command, r.Error)
		}
		for _, raw := range r.Data.Roles {
			var name string
			if json.Unmarshal(raw, &name) == nil {
				st.Roles[name] = ""
				continue
			}
			var role struct {
				Name string `json:"rolename"`
				Text string `json:"textdescription"`
			}
			if err := json.Unmarshal(raw, &role); err != nil {
				return st, fmt.Errorf("dynsec %s: %w", r.Command, err)
			}
			st.Roles[role.Name] = role.Text
		}
	}
	return st, nil
}

// RepairRoles brings the roles an organization has on the broker up to its
// scope, those whose mark does not say they already are, and reports how many
// it changed. A role that is not there is made with the login that needs it.
func (d *DynsecClient) RepairRoles(scope TenantScope, st BrokerState) (int, error) {
	d.cmdMu.Lock()
	defer d.cmdMu.Unlock()
	var cmds []map[string]interface{}
	for _, r := range []struct {
		name string
		acls []map[string]interface{}
	}{
		{fmt.Sprintf("org-%d-role", scope.OrgID), orgRoleACLs(scope)},
		{fmt.Sprintf("org-%d-ui-role", scope.OrgID), uiViewerACLs(scope)},
		{OrgWriterRole(scope.OrgID), uiWriterACLs(scope.OrgID)},
	} {
		if mark, there := st.Roles[r.name]; there && mark != roleMark(r.acls) {
			cmds = append(cmds, map[string]interface{}{"command": "modifyRole", "rolename": r.name, "acls": r.acls})
		}
	}
	if len(cmds) == 0 {
		return 0, nil
	}
	return len(cmds), d.send(cmds, newCorrID())
}

// Login is one of an organization's identities on the broker, as the
// database has it.
type Login struct {
	Username, Password string
	// Viewer: the read-only role of the web UI and of the external systems;
	// otherwise the edge role, which publishes the organization's data.
	Viewer   bool
	CanWrite bool // may request writes on the namespace (SetExternalWriter)
	Disabled bool
}

// RepairLogin makes a login on the broker what the database says it is, and
// reports whether there was anything to do. What is already right is not
// touched: the broker disconnects a client at every change to it.
func (d *DynsecClient) RepairLogin(scope TenantScope, l Login, st BrokerState) (bool, error) {
	d.cmdMu.Lock()
	defer d.cmdMu.Unlock()

	role, acls := fmt.Sprintf("org-%d-role", scope.OrgID), orgRoleACLs
	if l.Viewer {
		role, acls = fmt.Sprintf("org-%d-ui-role", scope.OrgID), uiViewerACLs
	}
	have, exists := st.Clients[l.Username]
	var cmds []map[string]interface{}
	if _, there := st.Roles[role]; !there {
		cmds = append(cmds, map[string]interface{}{"command": "createRole", "rolename": role, "acls": acls(scope)})
	}
	if !exists {
		cmds = append(cmds, map[string]interface{}{"command": "createClient", "username": l.Username, "password": l.Password,
			"roles": []map[string]interface{}{{"rolename": role}}})
	} else {
		if !slices.Contains(have.Roles, role) {
			cmds = append(cmds, map[string]interface{}{"command": "addClientRole", "username": l.Username, "rolename": role})
		}
		if have.mark != passwordMark(l.Username, l.Password) {
			cmds = append(cmds, map[string]interface{}{"command": "setClientPassword", "username": l.Username, "password": l.Password})
		}
	}
	switch writer := OrgWriterRole(scope.OrgID); {
	case l.CanWrite && !slices.Contains(have.Roles, writer):
		w := uiWriterACLs(scope.OrgID)
		cmds = append(cmds,
			map[string]interface{}{"command": "createRole", "rolename": writer, "acls": w},
			map[string]interface{}{"command": "modifyRole", "rolename": writer, "acls": w},
			map[string]interface{}{"command": "addClientRole", "username": l.Username, "rolename": writer, "priority": writerRolePriority})
	case !l.CanWrite && slices.Contains(have.Roles, writer):
		cmds = append(cmds, map[string]interface{}{"command": "removeClientRole", "username": l.Username, "rolename": writer})
	}
	if l.Disabled != have.Disabled {
		cmd := "enableClient"
		if l.Disabled {
			cmd = "disableClient"
		}
		cmds = append(cmds, map[string]interface{}{"command": cmd, "username": l.Username})
	}
	if len(cmds) == 0 {
		return false, nil
	}
	if err := d.send(cmds, newCorrID()); err != nil {
		return false, err
	}
	if _, there := st.Roles[role]; !there {
		st.Roles[role] = ""
	}
	return true, nil
}

// EnsureOrgUser provisions, or repairs, an organization's edge login. Like
// EnsureOrgViewer it is safe to call whatever is already there.
func (d *DynsecClient) EnsureOrgUser(scope TenantScope, username, password string) error {
	d.cmdMu.Lock()
	defer d.cmdMu.Unlock()
	role := fmt.Sprintf("org-%d-role", scope.OrgID)
	acls := orgRoleACLs(scope)
	return d.send([]map[string]interface{}{
		{"command": "createRole", "rolename": role, "acls": acls},
		{"command": "modifyRole", "rolename": role, "acls": acls},
		{"command": "createClient", "username": username, "password": password,
			"roles": []map[string]interface{}{{"rolename": role}}},
		{"command": "setClientPassword", "username": username, "password": password},
	}, newCorrID())
}

// Connected reports whether the broker can be asked anything now.
func (d *DynsecClient) Connected() bool {
	c, ok := d.client.(interface{ IsConnected() bool })
	return !ok || c.IsConnected()
}
