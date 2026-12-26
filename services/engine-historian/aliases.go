package main

import (
	"log"
	"math"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/sparkplug"
)

// The Sparkplug nodes that are not OpenEdge drivers.
//
// A device declares its metrics in its birth, with a name and a number each,
// and most of them send only the number after that. A birth is not retained
// and not queued for a host that is away: who has missed it does not know
// what the numbers are, and asks for another.

// aliases are the names of the metrics, by group and device
// ("group/node/device").
type aliases struct {
	mu     sync.Mutex
	groups map[string]map[string]*deviceNames
	clock  uint64
	asked  map[string]rebirthAsk // by node
}

type deviceNames struct {
	names map[uint64]string
	used  uint64
}

const (
	// A group is an organization's, and the ids of its nodes and devices are
	// what its devices say: one that takes a new id at every start must not
	// fill the memory of everybody's historian. The least recently heard goes.
	maxGroupDevices = 2000
	maxGroupNames   = 200000
	maxAsked        = 20000
)

// learn keeps the names of a device, in place of the least recently heard
// ones of its group when there is no more room.
func (a *aliases) learn(group, device string, names map[uint64]string) {
	if a.groups == nil {
		a.groups = map[string]map[string]*deviceNames{}
	}
	g := a.groups[group]
	if g == nil {
		g = map[string]*deviceNames{}
		a.groups[group] = g
	}
	delete(g, device)
	total := len(names)
	for _, d := range g {
		total += len(d.names)
	}
	for len(g) > 0 && (len(g) >= maxGroupDevices || total > maxGroupNames) {
		oldest, at := "", uint64(math.MaxUint64)
		for id, d := range g {
			if d.used < at {
				oldest, at = id, d.used
			}
		}
		total -= len(g[oldest].names)
		delete(g, oldest)
	}
	if total > maxGroupNames {
		return // more than there is room for, all by itself
	}
	a.clock++
	g[device] = &deviceNames{names: names, used: a.clock}
}

// of are the names of a device, nil when its birth was missed.
func (a *aliases) of(group, device string) map[uint64]string {
	d := a.groups[group][device]
	if d == nil {
		return nil
	}
	a.clock++
	d.used = a.clock
	return d.names
}

// rebirthAsk paces the requests to a node: a birth is all its metrics at once,
// and one that never says a name would be asked for ever.
type rebirthAsk struct {
	next time.Time
	wait time.Duration
	ours bool // a gateway of the platform: others may share the broker
}

const (
	rebirthWait    = time.Minute
	rebirthMaxWait = time.Hour
)

// may says whether a node can be asked now, and counts it as asked.
func (a *aliases) may(node string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	last, asked := a.asked[node]
	if asked && now.Before(last.next) {
		return false
	}
	wait := rebirthWait
	if asked && now.Sub(last.next) < last.wait {
		wait = min(2*last.wait, rebirthMaxWait) // it did not help
	}
	if a.asked == nil {
		a.asked = map[string]rebirthAsk{}
	}
	if !asked && len(a.asked) >= maxAsked {
		for n, r := range a.asked {
			if !r.ours && now.Sub(r.next) >= r.wait {
				delete(a.asked, n) // forgotten: the next time counts as the first
			}
		}
		if len(a.asked) >= maxAsked {
			return false
		}
	}
	a.asked[node] = rebirthAsk{next: now.Add(wait), wait: wait, ours: last.ours}
	return true
}

func (a *aliases) isOurs(node string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asked[node].ours
}

func (a *aliases) setOurs(node string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ask := a.asked[node]
	ask.ours = true
	a.asked[node] = ask
}

// nameMetrics learns the names in a birth, and gives them to the metrics that
// come without. It returns the names it gave: a message that has to wait for
// the database takes them along.
func (s *HistorianService) nameMetrics(t *sparkplug.TopicInfo, device string, metrics []sparkplug.Metric) map[uint64]string {
	if isOpenEdgeNode(t) {
		return nil // the number is the tag's id
	}
	a := &s.aliases
	a.mu.Lock()
	if isBirth(t) {
		names, zeros := map[uint64]string{}, 0
		for i := range metrics {
			if metrics[i].Alias == 0 {
				zeros++
			}
			if metrics[i].Name != "" {
				names[metrics[i].Alias] = metrics[i].Name
			}
		}
		if zeros > 1 {
			delete(names, 0) // not a number: these have none
		}
		a.learn(t.GroupID, device, names)
	}
	known := a.of(t.GroupID, device)
	var given map[uint64]string
	unknown := 0
	for i := range metrics {
		if metrics[i].Name != "" {
			continue
		}
		name := known[metrics[i].Alias]
		if name == "" {
			unknown++
			continue
		}
		if given == nil {
			given = map[uint64]string{}
		}
		metrics[i].Name, given[metrics[i].Alias] = name, name
	}
	a.mu.Unlock()
	if unknown > 0 {
		s.askRebirth(t.GroupID, t.EdgeNodeID, unknown)
	}
	return given
}

// askRebirth counts the metrics of a node that could not be named, and asks it
// for its births again, if it is a gateway of ours.
func (s *HistorianService) askRebirth(group, node string, unnamed int) {
	key := group + "/" + node
	if s.aliases.isOurs(key) {
		s.history.health.unnamed.Add(int64(unnamed))
		unnamed = 0
	}
	if !s.aliases.may(key, time.Now()) {
		return
	}
	s.later(func() {
		if !s.tags.knowsNode(group, node) {
			return
		}
		s.aliases.setOurs(key)
		s.history.health.unnamed.Add(int64(unnamed))
		now := sparkplug.GetTimestamp()
		b, err := sparkplug.EncodePayload(&sparkplug.Payload{Timestamp: now, NoSeq: true, Metrics: []sparkplug.Metric{{
			Name: sparkplug.MetricRebirth, DataType: sparkplug.DataTypeBoolean, Timestamp: now, Quality: sparkplug.QualityGood, Value: true}}})
		if err == nil {
			err = s.send(sparkplug.Topic(group, sparkplug.MessageTypeNCMD, node, ""), b)
		}
		if err != nil {
			log.Printf("[HISTORIAN] asking %s/%s for its births: %v", group, node, err)
			return
		}
		log.Printf("[HISTORIAN] %s/%s sends metrics by number and its birth was missed: asked for it again", group, node)
	})
}

// isOpenEdgeNode: the edge node of an OpenEdge driver.
func isOpenEdgeNode(t *sparkplug.TopicInfo) bool {
	_, isOrg := sparkplug.ParseGroupID(t.GroupID)
	_, isGateway := sparkplug.ParseEdgeNodeID(t.EdgeNodeID)
	return isOrg && isGateway
}

// isBirth: a message that declares the metrics of a device, or of a node, with
// the value each has.
func isBirth(t *sparkplug.TopicInfo) bool {
	return t.MessageType == sparkplug.MessageTypeDBIRTH || t.MessageType == sparkplug.MessageTypeNBIRTH
}

// metricSample is the value a metric brings; false when it brings none.
func (s *HistorianService) metricSample(tagInfo *TagInfo, t *sparkplug.TopicInfo, metric *sparkplug.Metric, payloadTs, arrived int64) (MQTTPayload, bool) {
	p := MQTTPayload{V: metric.Value, Q: sparkplug.ConvertSparkplugToLegacyQuality(metric.Quality)}
	if metric.IsNull || metric.Value == nil {
		if isBirth(t) && p.Q == good {
			return p, false // declared, and never read yet
		}
		p.V, p.Q = nil, bad
	}
	// Prefer the metric's own timestamp, then the payload's, then now.
	at, ok := s.takenAt(tagInfo, arrived, metric.Timestamp, payloadTs)
	if !ok {
		return p, false
	}
	p.Ts = at
	if isBirth(t) && p.Q < bad {
		// The device is back with the value it had: read before it went, and
		// good again from now on.
		if last := s.base.get(tagInfo.ID, s.cacheOrRedis()); last.known && last.quality == bad && p.Ts <= last.newest() {
			p.Ts = max(arrived, last.newest()+1)
		}
	}
	return p, true
}
