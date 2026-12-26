package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

// Which MQTT login a driver gets.
//
// Every driver used to get the manager's own login — on a central install the
// broker's administrator — so a compromised or buggy driver could publish
// cmd/write for any gateway of any organization, and read every
// organization's data. With DRIVER_MQTT_CREDENTIALS=organization (set by the
// central compose files) a driver gets its gateway's organization's login
// instead (org_mqtt_credentials): the role core-api keeps for it
// (internal/mqtt/dynsec.go) lets it publish its organization's data and
// receive the commands for that organization's gateways only.
//
// An edge box's broker knows none of those logins — its drivers use the box's
// local one — so the default stays the manager's own.

const (
	credsPlatform     = "platform"
	credsOrganization = "organization"
)

// driverMQTTLogin is the login, and the organization, a gateway's driver is
// started with. Organization mode falls back to the manager's own login, with
// a warning, for a gateway whose organization has no login yet: a driver
// that cannot reach the broker would stop the data, which is worse.
func driverMQTTLogin(ctx context.Context, db *sql.DB, mode string, gatewayID int,
	ownUser, ownPass string, ownOrg int) (user, pass string, org int) {
	if strings.ToLower(strings.TrimSpace(mode)) != credsOrganization || db == nil {
		return ownUser, ownPass, ownOrg
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := db.QueryRowContext(ctx, `
		SELECT c.username, c.password, s.org_id
		FROM gateways g
		JOIN areas a ON a.id = g.area_id
		JOIN sites s ON s.id = a.site_id
		JOIN org_mqtt_credentials c ON c.org_id = s.org_id
		WHERE g.id = $1`, gatewayID).Scan(&user, &pass, &org)
	if err == nil {
		pass, err = crypto.Open(pass)
	}
	if err != nil || user == "" || pass == "" {
		log.Printf("[DRIVER-MANAGER] WARNING: gateway %d: no MQTT login for its organization (%v); "+
			"its driver uses the manager's own", gatewayID, errOrEmpty(err))
		return ownUser, ownPass, ownOrg
	}
	return user, pass, org
}

func errOrEmpty(err error) error {
	if err == nil {
		return fmt.Errorf("empty credentials")
	}
	return err
}
