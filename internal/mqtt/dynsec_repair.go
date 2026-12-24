package mqtt

import (
	"crypto/sha256"
	"fmt"
	"slices"
)

// The broker keeps its logins and roles in a file of its own
// (dynamic-security.json). The database keeps them too, and the file can be
// lost or be another one — a new volume after a disaster, the standby server's
// broker after a failover — so the file is treated as a copy: whatever the
// database has and the broker has not is created again. See
// handlers.MQTTRoleReconciler, which decides when.

// BrokerState is what the broker's dynamic security holds.
type BrokerState struct {
	Clients map[string]BrokerClient
	Roles   map[string]bool
}

// State reads the broker's logins and roles.
func (d *DynsecClient) State() (BrokerState, error) {
	d.cmdMu.Lock()
	defer d.cmdMu.Unlock()
	st := BrokerState{Clients: map[string]BrokerClient{}, Roles: map[string]bool{}}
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
	if resp, err = d.exchange([]map[string]interface{}{{"command": "listRoles", "verbose": false}}, newCorrID()); err != nil {
		return st, err
	}
	for _, r := range resp.Responses {
		if r.Error != "" {
			return st, fmt.Errorf("dynsec %s: %s", r.Command, r.Error)
		}
		for _, name := range r.Data.Roles {
			st.Roles[name] = true
		}
	}
	return st, nil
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
	if !st.Roles[role] {
		cmds = append(cmds, map[string]interface{}{"command": "createRole", "rolename": role, "acls": acls(scope)})
	}
	if !exists {
		cmds = append(cmds, map[string]interface{}{"command": "createClient", "username": l.Username, "password": l.Password,
			"roles": []map[string]interface{}{{"rolename": role}}})
	} else {
		if !slices.Contains(have.Roles, role) {
			cmds = append(cmds, map[string]interface{}{"command": "addClientRole", "username": l.Username, "rolename": role})
		}
		if d.passwords[l.Username] != sha256.Sum256([]byte(l.Password)) {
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
	st.Roles[role] = true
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

// remember notes the passwords a batch of commands set.
func (d *DynsecClient) remember(commands []map[string]interface{}, existed map[string]bool) {
	if d.passwords == nil {
		d.passwords = map[string][sha256.Size]byte{}
	}
	for _, c := range commands {
		user, _ := c["username"].(string)
		switch c["command"] {
		case "createClient":
			if existed["createClient"] {
				continue // it kept the password it had
			}
		case "setClientPassword":
		case "deleteClient":
			delete(d.passwords, user)
			continue
		default:
			continue
		}
		pass, _ := c["password"].(string)
		d.passwords[user] = sha256.Sum256([]byte(pass))
	}
}
