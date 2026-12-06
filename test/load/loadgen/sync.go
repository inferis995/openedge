package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/uns"
)

// The first namespace sync of a large plant: every tag's metadata and its
// machine's, published retained for the first time. -sync runs one pass of
// core-api's Syncer over the load organization with nothing recorded yet
// (uns_retained emptied for it), and prints how long it took.
//
//	loadgen -dsn … -mqtt 127.0.0.1:1884 -tags 100000 -sync           batched
//	loadgen -dsn … -mqtt 127.0.0.1:1884 -tags 100000 -sync -unbatched one publish at a time
//
// -unbatched hides the client's PublishBatch, so the Syncer publishes one
// message after the other, each waiting for its acknowledgement: what the
// first version of the namespace did.

type syncResult struct {
	Tags       int     `json:"tags"`
	Batched    bool    `json:"batched"`
	Published  int     `json:"published"`
	Seconds    float64 `json:"seconds"`
	PerSecond  float64 `json:"published_per_s"`
	SecondPass float64 `json:"second_pass_seconds"`
}

// oneByOne is an MQTT client without PublishBatch.
type oneByOne struct{ c *mqtt.Client }

func (o oneByOne) PublishWithQoS(topic string, payload interface{}, qos byte, retained bool) error {
	return o.c.PublishWithQoS(topic, payload, qos, retained)
}
func (o oneByOne) IsConnected() bool { return o.c.IsConnected() }

func runSync(ctx context.Context, db *sql.DB, org, nTags int, broker, user, pass string, batched bool) syncResult {
	if _, err := db.ExecContext(ctx, `DELETE FROM uns_retained WHERE org_id = $1`, org); err != nil {
		log.Fatalf("uns_retained: %v", err)
	}
	host, portS, _ := strings.Cut(broker, ":")
	port, _ := strconv.Atoi(portS)
	c := mqtt.NewClient(mqtt.Config{Host: host, Port: port, Username: user, Password: pass, CleanSession: true,
		ClientID: fmt.Sprintf("loadgen-sync-%d", time.Now().UnixNano())})
	if err := c.Connect(); err != nil {
		log.Fatalf("MQTT: %v", err)
	}
	r, err := timeSync(ctx, db, c, org, batched)
	c.Disconnect(250)
	if err != nil {
		log.Fatalf("sync: %v", err)
	}
	r.Tags = nTags
	return r
}

// timeSync runs two passes: the first, timed, then one with nothing to do.
func timeSync(ctx context.Context, db *sql.DB, c *mqtt.Client, org int, batched bool) (syncResult, error) {
	s := &uns.Syncer{DB: db, MQTT: c}
	if !batched {
		s.MQTT = oneByOne{c}
	}
	t0 := time.Now()
	res, err := s.SyncOrg(ctx, org)
	if err != nil {
		return syncResult{}, err
	}
	took := time.Since(t0).Seconds()
	t1 := time.Now()
	if _, err := s.SyncOrg(ctx, org); err != nil {
		return syncResult{}, err
	}
	return syncResult{Batched: batched, Published: res.Published, Seconds: took,
		PerSecond: float64(res.Published) / took, SecondPass: time.Since(t1).Seconds()}, nil
}

func printSync(r syncResult) {
	out, _ := json.MarshalIndent(r, "", "  ")
	fmt.Println(string(out))
}
