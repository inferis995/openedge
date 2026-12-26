package main

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/db"
)

// A driver talks to devices nobody here controls, and parses what they send.
// It is given what it needs and nothing else: a database login of its own
// (internal/db/drivers.go), the key of the stored secrets only where it reads
// one, and a container without privileges.

// credsOwn, for DRIVER_DB_CREDENTIALS: the drivers' login is their own, which
// is the default; credsPlatform is the server's, as before 4.0.
const credsOwn = "own"

// driversWithSecrets read a secret core-api stores encrypted: the client key of
// an OPC UA gateway (internal/opcua), the keys of the wireless meters.
var driversWithSecrets = map[string]bool{"OPC_UA": true, "WMBUS": true}

// driverDBLogin is the database login of the drivers. Where PostgreSQL does not
// let the server make a role for them, they work with the server's, as they
// always did; any other failure is an error, and the driver is started at the
// next round rather than with more rights than it should have.
func (m *Manager) driverDBLogin(ctx context.Context) (user, password string, err error) {
	if strings.EqualFold(strings.TrimSpace(getEnv("DRIVER_DB_CREDENTIALS", credsOwn)), credsPlatform) {
		return m.dbCfg.User, m.dbCfg.Password, nil
	}
	if m.driverDBUser != "" {
		return m.driverDBUser, m.driverDBPassword, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	user, password, err = db.DriverLogin(ctx, m.database, m.dbCfg)
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "42501" {
		log.Printf("[DRIVER-MANAGER] WARNING: the drivers use the server's own database login: %s may not make a role for them (%s). "+
			"Give it CREATEROLE, or set DRIVER_DB_CREDENTIALS=platform if that is how it should be", m.dbCfg.User, pe.Message)
		user, password, err = m.dbCfg.User, m.dbCfg.Password, nil
	}
	if err != nil {
		return "", "", err
	}
	m.driverDBUser, m.driverDBPassword = user, password
	return user, password, nil
}

// maxDriverProcesses is far above what a driver uses, threads included.
const maxDriverProcesses = 512

// unprivileged takes from a driver's container what it does not use: Linux
// capabilities, new privileges, a file system it can change (its spool is a
// volume of its own), an unlimited number of processes.
func unprivileged(h *container.HostConfig) {
	pids := int64(maxDriverProcesses)
	h.CapDrop = []string{"ALL"}
	h.SecurityOpt = []string{"no-new-privileges:true"}
	h.ReadonlyRootfs = true
	h.Tmpfs = map[string]string{"/tmp": "rw,noexec,nosuid,nodev,size=16m"}
	h.PidsLimit = &pids
}

// isUnprivileged tells whether the container was made with unprivileged.
func isUnprivileged(h *container.HostConfig) bool {
	return h != nil && h.ReadonlyRootfs && len(h.CapDrop) == 1 && h.CapDrop[0] == "ALL"
}
