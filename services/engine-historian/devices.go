package main

import (
	"log"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/naming"
	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
)

// The Sparkplug devices, and their deaths.

// devices is what has been heard from each: which tags are whose, and which
// device is dead.
type devices struct {
	mu   sync.RWMutex
	tags map[string]map[int]deviceTag // by "group/node/device"
	of   map[int]string               // the device that sent each tag last
	// session is the bdSeq in the last birth of each node ("group/node"), of
	// maxAsked nodes: their ids are what they say.
	session map[string]uint64
	dead    map[string]int64 // since when (epoch ms)
}

// deviceTag is a tag of a device, and its place among the workers.
type deviceTag struct {
	key  string
	info TagInfo
}

func deviceKey(t *sparkplug.TopicInfo) string {
	return t.GroupID + "/" + t.EdgeNodeID + "/" + t.DeviceID
}

func nodeKey(t *sparkplug.TopicInfo) string { return t.GroupID + "/" + t.EdgeNodeID }

// saw records that a device sent a value of a tag, that arrived at an instant:
// it was alive then.
func (d *devices) saw(device, key string, t *TagInfo, at int64) {
	d.mu.RLock()
	known, there := d.tags[device][t.ID] // of no other device then
	died, dead := d.dead[device]
	d.mu.RUnlock()
	back := dead && at >= died
	if there && !back && known.key == key && known.info == *t {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tags == nil {
		d.tags, d.of = map[string]map[int]deviceTag{}, map[int]string{}
	}
	if was, ok := d.of[t.ID]; ok && was != device {
		// A device with a new id: the end of the old one is not this value's.
		if delete(d.tags[was], t.ID); len(d.tags[was]) == 0 {
			delete(d.tags, was)
			delete(d.dead, was)
		}
	}
	if d.tags[device] == nil {
		d.tags[device] = map[int]deviceTag{}
	}
	d.tags[device][t.ID], d.of[t.ID] = deviceTag{key: key, info: *t}, device
	if back && d.dead[device] <= at {
		delete(d.dead, device)
	}
}

// born remembers the session a node's birth belongs to.
func (d *devices) born(node string, metrics []sparkplug.Metric) {
	seq, ok := sessionOf(metrics)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session == nil {
		d.session = map[string]uint64{}
	}
	delete(d.session, node)
	if ok && len(d.session) < maxAsked {
		d.session[node] = seq
	}
}

// overtaken: a node's death is of a session that is over. A broker may find
// out that a connection was lost after the node has made another one, and
// publishes the old will after the new birth; bdSeq is there to tell.
func (d *devices) overtaken(node string, metrics []sparkplug.Metric) bool {
	seq, ok := sessionOf(metrics)
	d.mu.RLock()
	defer d.mu.RUnlock()
	now, known := d.session[node]
	return ok && known && seq != now
}

func sessionOf(metrics []sparkplug.Metric) (uint64, bool) {
	for i := range metrics {
		if metrics[i].Name == "bdSeq" && !metrics[i].IsNull {
			f, ok := historianNumber(metrics[i].Value)
			return uint64(max(f, 0)), ok
		}
	}
	return 0, false
}

// die is every tag seen from what a DDEATH (a device) or an NDEATH (an edge
// node and all its devices) announces the end of.
//
// NDEATH is a NODE-level topic (spBv1.0/{group}/NDEATH/{node}), so DeviceID is
// empty. Building the usual "group/node/device" key produced "group/node/" —
// which matches nothing, so an entire edge node dying marked NOTHING offline:
// the dashboard kept showing its last values and the trend drew a straight
// line across the outage, indistinguishable from a stable process.
func (d *devices) die(t *sparkplug.TopicInfo, at int64) []deviceTag {
	key, node := deviceKey(t), t.MessageType == sparkplug.MessageTypeNDEATH
	if node {
		key = nodeKey(t) + "/"
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []deviceTag
	for k, tags := range d.tags {
		if k != key && (!node || !strings.HasPrefix(k, key)) {
			continue
		}
		if d.dead == nil {
			d.dead = map[string]int64{}
		}
		d.dead[k] = at
		for id := range tags {
			out = append(out, tags[id])
		}
	}
	return out
}

// goneDevice is a dead device's tags and the time of its death.
type goneDevice struct {
	at   int64
	tags []TagInfo
}

func (d *devices) gone() []goneDevice {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]goneDevice, 0, len(d.dead))
	for k, at := range d.dead {
		g := goneDevice{at: at}
		for id := range d.tags[k] {
			g.tags = append(g.tags, d.tags[k][id].info)
		}
		out = append(out, g)
	}
	return out
}

// handleDeath ends the values of the tags of a device or a node, each on its
// tag's worker: a node that reconnects dies and is born again within
// milliseconds, and the two have to be taken in the order they came. So all of
// this is on the goroutine that reads the broker, and asks nobody.
func (s *HistorianService) handleDeath(topic *sparkplug.TopicInfo, m message, t *ticket) {
	node := topic.MessageType == sparkplug.MessageTypeNDEATH
	if node {
		if p, err := sparkplug.DecodePayloadProtobuf(m.Payload); err == nil && s.devices.overtaken(nodeKey(topic), p.Metrics) {
			log.Printf("[HISTORIAN] Sparkplug NDEATH for %s ignored: it is of a session that was over", nodeKey(topic))
			return
		}
	}
	tags := s.devices.die(topic, m.At)
	log.Printf("[HISTORIAN] Sparkplug %s received for %s: %d tags have no value now", topic.MessageType, strings.TrimSuffix(deviceKey(topic), "/"), len(tags))
	for i := range tags {
		s.endOnWorker(&tags[i], m.At, t)
	}
	if !node || isOpenEdgeNode(topic) {
		return // a gateway of ours says so on its health topic too
	}
	// Those it has not sent since this process started: its gateway knows.
	t.hold()
	if !s.later(func() {
		defer t.release()
		heard := make(map[int]bool, len(tags))
		for i := range tags {
			heard[tags[i].info.ID] = true
		}
		all, err := s.tags.allOf(topic.GroupID, topic.EdgeNodeID)
		if err != nil {
			s.eventLog.printf("[HISTORIAN] the tags of %s: %v", nodeKey(topic), err)
			return
		}
		quiet := all[:0]
		for i := range all {
			if !heard[all[i].ID] {
				quiet = append(quiet, all[i])
			}
		}
		s.recall(quiet)
		for i := range quiet {
			s.endOnWorker(&deviceTag{key: metricKey(topic, quiet[i].Alias), info: quiet[i]}, m.At, t)
		}
	}) {
		t.release()
	}
}

func (s *HistorianService) endOnWorker(d *deviceTag, at int64, t *ticket) {
	t.hold()
	tag := d.info
	s.shards.run(d.key, func() {
		s.addHeld(s.endValues([]TagInfo{tag}, time.UnixMilli(at)), t)
		t.release()
	})
}

// metricKey is the place among the workers of a metric that is named.
func metricKey(t *sparkplug.TopicInfo, name string) string {
	return nodeKey(t) + "/" + naming.Slug(name)
}
