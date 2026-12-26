package telecontrol

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

const (
	saveEvery = 10 * time.Second
	dbLimit   = 5 * time.Second
	// discoveryLimit is how long a station has to send all its points, and
	// saveLimit the database to keep them.
	discoveryLimit = 5 * time.Minute
	saveLimit      = time.Minute
	// maxPoints bounds what is kept of one station for the import.
	maxPoints = 20000
)

// Monitor keeps, for a driver, what the pages of a telecontrol gateway show:
// the state of the link, the points the station sent, the commands it was
// given. One is made for each connection configured.
type Monitor struct {
	db       *sql.DB // nil on a test bench: nothing is written
	gateway  int
	protocol string // IEC_104, DNP3
	backlog  func() int64
	limit    time.Duration // of a discovery

	mu     sync.Mutex
	link   Link
	points map[[2]string]Point // by address and kind
	news   chan struct{}
	asking atomic.Bool
}

// NewMonitor makes the monitor of a gateway. backlog is how many bytes wait to
// reach the platform.
func NewMonitor(db *sql.DB, gateway int, protocol string, backlog func() int64) *Monitor {
	return &Monitor{db: db, gateway: gateway, protocol: protocol, backlog: backlog, limit: discoveryLimit, points: map[[2]string]Point{}, news: make(chan struct{}, 1),
		link: Link{GatewayID: gateway, Protocol: protocol}}
}

// Connected takes the state of the link: with which address, or why there is
// none.
func (m *Monitor) Connected(up bool, address, info string) {
	m.mu.Lock()
	m.link.Connected, m.link.Info = up, info
	if address != "" {
		m.link.Address = address
	}
	m.mu.Unlock()
	select {
	case m.news <- struct{}{}:
	default:
	}
}

// Heard takes note that the station said something.
func (m *Monitor) Heard(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.link.LastRx = &now
}

// Saw takes a point as the station sent it: event is a change it recorded,
// at the point's SourceTime if it says when.
func (m *Monitor) Saw(p *Point, event bool) {
	if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
		p.Value, p.Quality, p.Flags = 0, models.QualityBad, strings.TrimPrefix(p.Flags+",NaN", ",")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if event {
		m.link.Events++
		m.link.LastEvent = &p.SeenAt
		if p.SourceTime != nil {
			lag := p.SeenAt.Sub(*p.SourceTime).Milliseconds()
			m.link.LastSource, m.link.LagMs = p.SourceTime, &lag
		}
	}
	key := [2]string{p.Address, p.Kind}
	if _, known := m.points[key]; known || len(m.points) < maxPoints {
		m.points[key] = *p
	}
}

// Keep writes the state of the link until ctx ends. notice is what else people
// should know of it, asked every time.
func (m *Monitor) Keep(ctx context.Context, notice func() string) {
	if m.db == nil {
		return
	}
	tick := time.NewTicker(saveEvery)
	defer tick.Stop()
	for {
		m.save(notice)
		select {
		case <-ctx.Done():
			m.Connected(false, "", "")
			m.save(func() string { return "" })
			return
		case <-tick.C:
		case <-m.news:
		}
	}
}

func (m *Monitor) save(notice func() string) {
	m.mu.Lock()
	l := m.link
	m.mu.Unlock()
	l.SpoolBytes = m.backlog()
	notices := []string{l.Info, notice()}
	if l.Connected && l.LagMs != nil && *l.LagMs < -aheadLimit.Milliseconds() {
		notices = append(notices, fmt.Sprintf("the station's clock is %s ahead: its times are not used", (time.Duration(-*l.LagMs)*time.Millisecond).Round(time.Second)))
	}
	l.Info = strings.Join(slices.DeleteFunc(notices, func(s string) bool { return s == "" }), "; ")
	ctx, cancel := context.WithTimeout(context.Background(), dbLimit)
	defer cancel()
	if err := SaveLink(ctx, m.db, &l); err != nil {
		log.Printf("the state of the link was not saved: %v", err)
	}
}

// Discover has the station send all its points, with ask, and saves what is
// known of it for the import. It runs by itself; a second request while one
// runs is the same request.
func (m *Monitor) Discover(ask func(ctx context.Context) error) {
	if m.db == nil || !m.asking.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer m.asking.Store(false)
		m.discovery("running", nil)
		ctx, cancel := context.WithTimeout(context.Background(), m.limit)
		err := ask(ctx)
		cancel()
		m.mu.Lock()
		points := make([]Point, 0, len(m.points))
		for k := range m.points {
			points = append(points, m.points[k])
		}
		m.mu.Unlock()
		if len(points) > 0 || err == nil {
			// The points of a station that did not finish in time are saved
			// too: with a time of their own.
			ctx, cancel := context.WithTimeout(context.Background(), saveLimit)
			err = errors.Join(err, SavePoints(ctx, m.db, m.gateway, points))
			cancel()
		}
		status := "done"
		if err != nil {
			status = "error"
		}
		m.discovery(status, err)
		log.Printf("the points of the station: %s, %d", status, len(points))
	}()
}

func (m *Monitor) discovery(status string, failure error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbLimit)
	defer cancel()
	why := ""
	if failure != nil {
		why = failure.Error()
	}
	if err := SetDiscovery(ctx, m.db, m.gateway, m.protocol, status, why); err != nil {
		log.Printf("the state of the search for points was not saved: %v", err)
	}
}

// Command records in the audit log what the station did with a command: who
// asked for it is in core-api's own entry. driver is the driver's name, as in
// iec104.command.
func (m *Monitor) Command(driver string, tag *models.Tag, value interface{}, result string, failure error) {
	if m.db == nil {
		return
	}
	if failure != nil {
		result = failure.Error()
	}
	source := fmt.Sprintf("driver-%s:%d", driver, m.gateway)
	details, err := json.Marshal(map[string]interface{}{"tag_id": tag.ID, "code": tag.Code, "value": value, "result": result, "gateway_id": m.gateway})
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), dbLimit)
		defer cancel()
		_, err = m.db.ExecContext(ctx, `
			INSERT INTO audit_logs (user_id, username, action, ip_address, user_agent, details, success)
			VALUES (NULL, $1, $2, '0.0.0.0', $3, $4, $5)`, source, driver+".command", "openedge/"+source, details, failure == nil)
	}
	if err != nil {
		log.Printf("the command of %s is not in the audit log: %v", tag.Alias, err)
	}
}
