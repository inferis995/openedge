package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/client"
)

// dockerd answers the two calls cleanSpools makes, and records the deletions.
type dockerd struct{ deleted []string }

func (d *dockerd) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes"):
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"Volumes":[
			{"Name":"openedge-spool-1","Labels":{"io.openedge.spool.gateway":"1"}},
			{"Name":"openedge-spool-2","Labels":{"io.openedge.spool.gateway":"2"}}]}`)
	case r.Method == http.MethodDelete:
		d.deleted = append(d.deleted, r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
		w.WriteHeader(http.StatusNoContent)
	}
}

func TestOnlyTheSpoolOfADeletedGatewayIsDeleted(t *testing.T) {
	d := &dockerd{}
	srv := httptest.NewServer(d)
	defer srv.Close()
	cli, err := client.NewClientWithOpts(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithVersion("1.47"))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{dockerClient: cli, ctx: context.Background()}
	check := func(gateways map[int]bool) {
		m.spoolsCheckedAt = time.Time{}
		m.cleanSpools(gateways)
	}
	check(map[int]bool{1: true})
	if len(d.deleted) != 0 {
		t.Fatalf("deleted at first sight: %v", d.deleted)
	}
	m.spoolsGone["openedge-spool-2"] = time.Now().Add(-spoolKeptFor)
	check(nil) // no gateways at all: not a plant without machines
	if len(d.deleted) != 0 {
		t.Fatalf("an empty database deleted %v", d.deleted)
	}
	check(map[int]bool{1: true, 2: true}) // it is back: a restore
	check(map[int]bool{1: true})
	if len(d.deleted) != 0 {
		t.Fatalf("the hour did not start again: %v", d.deleted)
	}
	m.spoolsGone["openedge-spool-2"] = time.Now().Add(-spoolKeptFor)
	check(map[int]bool{1: true})
	if len(d.deleted) != 1 || d.deleted[0] != "openedge-spool-2" {
		t.Errorf("deleted %v, want the spool of gateway 2", d.deleted)
	}
}

// A driver made before the spools had volumes is made again.
func TestADriverWithoutItsSpoolVolumeIsRecognised(t *testing.T) {
	c := runningDriver()
	if hasSpool(c, 7) {
		t.Error("a container without mounts has a spool")
	}
	c.Mounts = []container.MountPoint{{Type: mount.TypeVolume, Name: "openedge-spool-7", Destination: driverSpoolDir}}
	if !hasSpool(c, 7) || hasSpool(c, 8) {
		t.Error("the volume of gateway 7 is gateway 7's spool, and no other's")
	}
}
