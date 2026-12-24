package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/volume"
)

// The drivers' disk spools (internal/mqtt): what a driver reads while the
// broker cannot be reached.
//
// A driver's container is thrown away and made again at every update, change of
// settings or start of this manager on an out-of-date one, and the spool was
// in the container. Restarting things is what people do during an outage, so
// it went when it was needed. Each gateway has a volume of its own: a driver
// that may hold one organization's broker login has no business reading
// another's values.

// driverSpoolDir is the drivers' SPOOL_DIR, which they use when none is set.
const driverSpoolDir = "/var/lib/openedge/spool"

// spoolLabel marks a spool volume with its gateway's id: what makes a volume
// ours to delete.
const spoolLabel = "io.openedge.spool.gateway"

// spoolKeptFor is how long the volume of a gateway that is no longer in the
// database is kept.
const spoolKeptFor = time.Hour

func spoolVolume(gatewayID int) string { return fmt.Sprintf("openedge-spool-%d", gatewayID) }

// spoolMount mounts the gateway's volume. Docker makes it if it is not there.
func spoolMount(gatewayID int) mount.Mount {
	return mount.Mount{
		Type: mount.TypeVolume, Source: spoolVolume(gatewayID), Target: driverSpoolDir,
		VolumeOptions: &mount.VolumeOptions{Labels: map[string]string{spoolLabel: strconv.Itoa(gatewayID)}},
	}
}

func hasSpool(c *container.InspectResponse, gatewayID int) bool {
	for i := range c.Mounts {
		if m := &c.Mounts[i]; m.Type == mount.TypeVolume && m.Name == spoolVolume(gatewayID) && m.Destination == driverSpoolDir {
			return true
		}
	}
	return false
}

// cleanSpools deletes the volumes of the gateways that have been gone from the
// database for a while. An empty database (a restore under way, a wrong
// DB_NAME) says nothing about gateways and deletes nothing.
func (m *Manager) cleanSpools(gateways map[int]bool) {
	if len(gateways) == 0 || time.Since(m.spoolsCheckedAt) < 10*time.Minute {
		return
	}
	m.spoolsCheckedAt = time.Now()
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()
	list, err := m.dockerClient.VolumeList(ctx, volume.ListOptions{Filters: filters.NewArgs(filters.Arg("label", spoolLabel))})
	if err != nil {
		log.Printf("[DRIVER-MANAGER] listing the drivers' spools: %v", err)
		return
	}
	gone := map[string]time.Time{}
	for _, v := range list.Volumes {
		id, err := strconv.Atoi(v.Labels[spoolLabel])
		if err != nil || gateways[id] {
			continue
		}
		since, seen := m.spoolsGone[v.Name]
		if !seen {
			since = time.Now()
		}
		if time.Since(since) >= spoolKeptFor {
			// Not forced: a volume still in use stays.
			if err := m.dockerClient.VolumeRemove(ctx, v.Name, false); err == nil {
				log.Printf("[DRIVER-MANAGER] Gateway %d no longer exists: deleted its spool", id)
				continue
			}
		}
		gone[v.Name] = since
	}
	m.spoolsGone = gone
}
