package fielddriver

import (
	"encoding/json"
	"log"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/topics"
	"github.com/ralph/industrial-edge-middleware/internal/version"
)

// Status is a driver's diagnostics: the body of topics.GatewayStatus.
type Status struct {
	Gateway int       `json:"gateway_id"`
	Driver  string    `json:"driver"`
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Started time.Time `json:"started_at"`

	// State is online, error (the device does not answer, no tag is heard any
	// more, or the gateway is not configured properly), disabled, simulated or
	// starting.
	State string    `json:"state"`
	Error string    `json:"error,omitempty"`
	Since time.Time `json:"since"`
	// Device is primary or backup on a redundant pair, else empty.
	Device string `json:"device,omitempty"`
	// Drops is how many times the device stopped answering.
	Drops int64 `json:"drops"`

	Tags  TagCounts   `json:"tags"`
	Scans []ScanStats `json:"scans"`
	// Reads and Published count values since the start.
	Reads     int64 `json:"reads"`
	Published int64 `json:"published"`
	// Backlog is how many bytes wait on disk for the broker.
	Backlog int64 `json:"backlog_bytes"`

	WritesOK       int64  `json:"writes_ok"`
	WritesFailed   int64  `json:"writes_failed"`
	LastWriteError string `json:"last_write_error,omitempty"`

	// Problems are the tags that are not good and why, the first MaxProblems
	// of them; Tags counts them all.
	Problems []Problem `json:"problems"`
}

// TagCounts are a gateway's tags by quality. Waiting have not been heard yet.
type TagCounts struct {
	Total     int `json:"total"`
	Good      int `json:"good"`
	Uncertain int `json:"uncertain"`
	Bad       int `json:"bad"`
	Waiting   int `json:"waiting"`
	Disabled  int `json:"disabled"`
	Forced    int `json:"forced"`
}

// ScanStats is how the reading at one rate goes.
type ScanStats struct {
	EveryMs   int64   `json:"every_ms"`
	Tags      int     `json:"tags"`
	LastMs    float64 `json:"last_ms"`
	AverageMs float64 `json:"average_ms"`
	LongestMs float64 `json:"longest_ms"`
	// Overruns are the readings skipped because the one before had not ended.
	Overruns int64 `json:"overruns"`
}

// Problem is a tag that is not good.
type Problem struct {
	Tag     int       `json:"tag_id"`
	Alias   string    `json:"alias"`
	Address string    `json:"address"`
	Quality int       `json:"quality"`
	Reason  string    `json:"reason"`
	Message string    `json:"message,omitempty"`
	Since   time.Time `json:"since"`
}

// MaxProblems is how many tags the diagnostics name.
const MaxProblems = 200

// SetConnected says whether the device answers. A scanned protocol does not
// need it: its Scan says so.
func (r *Runtime) SetConnected(up bool, err error) {
	r.stateMu.Lock()
	same := r.up != nil && *r.up == up
	message := ""
	if err != nil {
		message = err.Error()
	}
	changed := !same || (!up && (r.upErr == nil || r.upErr.Error() != message))
	if !same {
		if r.up != nil && !up {
			r.drops++
		}
		r.up, r.upSince = &up, time.Now()
	}
	r.upErr = err
	r.stateMu.Unlock()
	if !up {
		r.gate.lost(reasonOr(err), message)
	}
	if !changed {
		return
	}
	if up {
		log.Print("the device answers")
	} else {
		log.Printf("the device does not answer: %s", message)
	}
	r.publishHealth()
}

// reasonOr is the reason of an error of the whole connection.
func reasonOr(err error) string {
	if f, ok := err.(Fault); ok {
		return f.Reason
	}
	return models.ReasonComm
}

func (r *Runtime) state() (state, message string, since time.Time) {
	silent := r.gate.silent()
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	switch {
	case r.mode == "disabled":
		return r.mode, "", r.upSince
	case r.mode == "refused":
		return "error", r.refusal, r.upSince
	case r.up == nil:
		return "starting", "", r.upSince
	case !*r.up:
		if r.upErr != nil {
			message = r.upErr.Error()
		}
		return "error", message, r.upSince
	case r.mode == "simulated":
		return r.mode, "", r.upSince
	case silent:
		// The broker or the bus answers, and none of what is behind it does.
		return "error", "connected, but nothing is received from any tag", r.upSince
	}
	return "online", "", r.upSince
}

// publishHealth and publishState are not kept while the broker is away: an old
// state is no use, and it would take the values' place on the disk.
func (r *Runtime) publishHealth() {
	word := map[string]string{"online": "online", "simulated": "online", "error": "error", "disabled": "offline"}
	state, _, _ := r.state()
	if w := word[state]; w != "" {
		if err := r.conn.PublishNow(topics.Health(r.OrgID, r.GatewayID), w, 1, true); err != nil {
			log.Printf("the gateway's state was not sent: %v", err)
		}
	}
}

// publishState sends the gateway's state and the diagnostics.
func (r *Runtime) publishState() {
	r.publishHealth()
	b, err := json.Marshal(r.Status())
	if err == nil {
		err = r.conn.PublishNow(topics.GatewayStatus(r.OrgID, r.GatewayID), b, 0, true)
	}
	if err != nil {
		log.Printf("the diagnostics were not sent: %v", err)
	}
}

// Status is how the driver stands.
func (r *Runtime) Status() *Status {
	st := &Status{Gateway: r.GatewayID, Driver: r.Name, Version: version.Get().Version, At: time.Now(), Started: r.started,
		Backlog: r.backlog(), Scans: []ScanStats{}, Problems: []Problem{}}
	st.State, st.Error, st.Since = r.state()
	r.gate.counts(st)
	sort.Slice(st.Problems, func(i, j int) bool { return st.Problems[i].Tag < st.Problems[j].Tag })
	st.Problems = st.Problems[:min(len(st.Problems), MaxProblems)]
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if cfg := r.Config(); cfg != nil && len(cfg.backup()) > 0 {
		if st.Device = "primary"; r.backup {
			st.Device = "backup"
		}
	}
	st.Drops, st.WritesOK, st.WritesFailed, st.LastWriteError = r.drops, r.writesOK, r.writesBad, r.lastWrite
	for _, g := range r.stats {
		if len(g.Tags) > 0 {
			st.Scans = append(st.Scans, ScanStats{EveryMs: g.Every.Milliseconds(), Tags: len(g.Tags), LastMs: ms(g.last),
				AverageMs: ms(g.average), LongestMs: ms(g.longest), Overruns: g.overruns})
		}
	}
	return st
}
