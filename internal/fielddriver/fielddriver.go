// Package fielddriver is what every driver has in common: the configuration
// and its changes, the connections to the database and the broker, when each
// tag is read, what becomes of a reading before it is published (type,
// conversion, filter, quality, deadband), the writes and their confirmation,
// the alarms, the gateway's state and its diagnostics.
//
// A driver adds the protocol, and only that. There used to be fourteen copies
// of the rest, each with the defects of its own.
//
//	func main() { fielddriver.Main("s7", newProtocol) }
//
// docs/drivers/README.md says how to write one.
package fielddriver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/otident"
)

// Protocol speaks with the devices of one gateway.
//
// It is one of two kinds, or both: a Scanner is asked for values, and one that
// is not (a bus that speaks when something changes) calls Runtime.Report and
// Runtime.SetConnected on its own.
type Protocol interface {
	// Configure takes the gateway's configuration, at the start and at every
	// change of it, and lets go of what the previous one needed. A point that
	// cannot be read as it is written is refused with cfg.Reject; an error is
	// of the whole gateway: its connection is not configured properly. It is
	// never called while Scan or Write runs.
	Configure(ctx context.Context, cfg *Config) error
	// Close lets go of the devices. Configure may follow: a gateway switched
	// off and on again.
	Close()
}

// Scanner is a protocol that reads when it is told to.
type Scanner interface {
	// Scan reads the tags of a group and reports each of them, once, with
	// Runtime.Report. An error means that the device does not answer: every
	// tag of the gateway turns bad and Scan is called again after a pause. It
	// connects when it is not connected. A group without tags asks whether
	// the device is there.
	Scan(ctx context.Context, g *Group) error
}

// Writer is a protocol that can command.
type Writer interface {
	// Write writes a value, already checked against the tag's type and in the
	// device's own units, and reads it back. An error means that the device
	// does not hold it. It can be called while Scan runs, one at a time: the
	// client of the protocol takes one request at a time and the two
	// alternate.
	Write(ctx context.Context, w *Write) (Written, error)
}

// Identifier is a protocol that can ask a device what it is, for the OT asset
// inventory. Read-only.
type Identifier interface {
	Identify(ctx context.Context) ([]otident.Identity, error)
}

// Group is the tags read at one rate.
type Group struct {
	Every time.Duration
	Tags  []*models.Tag
	// Plan is the protocol's, to keep what it works out of the tags (the
	// blocks to read). It is nil when the group is new: after every
	// Configure.
	Plan interface{}
}

// Write is one command.
type Write struct {
	Tag   *models.Tag
	Value interface{}
	// Release gives a BACnet point back instead of writing Value.
	Release bool
}

// Written is what a device made of a command it took.
type Written struct {
	// Read is what the device holds now, nil when it cannot be read back.
	Read interface{}
	// ReadErr is why it could not be read.
	ReadErr error
	// Message, if set, is what the device answered ("selected and operated").
	Message string
	// Later: the outcome comes by itself, with the next report of the point.
	// Nothing is read back.
	Later bool
}

// Reading is what a device said of a point.
type Reading struct {
	Tag int
	// Value is as the device gave it: any Go number, bool, string.
	Value interface{}
	// Err is why there is no value: a Fault, or any error (ReasonDevice).
	Err error
	// Quality and Reason are the device's own judgement of the value, good
	// when it has none.
	Quality int
	Reason  string
	// Message says more than the reason, in the diagnostics: the device's own
	// code for it.
	Message string
	// At is when it was read; zero: now. Only an Event has another time: a
	// value read now that has not changed since yesterday is the value of now.
	At time.Time
	// SourceUs is the device's own time of the value, in microseconds.
	SourceUs int64
	// Event is a change the device recorded by itself, maybe a while ago, at
	// At: it is published even when it equals the last one, because it
	// happened. One older than the current value goes to the history only.
	Event bool
	// NoAlarms keeps the alarm rules from judging it: a record a data logger
	// sends hours later.
	NoAlarms bool

	known    bool // the last one, taken again
	readBack bool // after a command
}

// Fault is an error of a point, with the reason its quality carries.
type Fault struct {
	Reason string
	Err    error
}

func (f Fault) Error() string { return f.Err.Error() }
func (f Fault) Unwrap() error { return f.Err }

// ConfigFault is a point that will not be read until its configuration is
// corrected: an address that does not exist, a type that does not match.
func ConfigFault(format string, args ...interface{}) error {
	return Fault{models.ReasonConfig, fmt.Errorf(format, args...)}
}

// CommFault is a point whose device did not answer, on a gateway whose others
// do.
func CommFault(err error) error { return Fault{models.ReasonComm, err} }

// SensorFault is a device that answers, and says that what it measures with is
// broken.
func SensorFault(format string, args ...interface{}) error {
	return Fault{models.ReasonSensor, fmt.Errorf(format, args...)}
}

func reasonOf(err error) string {
	var f Fault
	if errors.As(err, &f) && f.Reason != "" {
		return f.Reason
	}
	return models.ReasonDevice
}

// Config is the configuration of a gateway: what a protocol needs to read its
// tags.
type Config struct {
	Gateway models.Gateway
	OrgID   int
	OrgName string
	Site    string
	Area    string
	// Tags are the tags to read: not those switched off.
	Tags []models.Tag
	// ConnectionChanged is false when the connection to the device is as in
	// the previous Configure: it can stay open.
	ConnectionChanged bool

	connection map[string]interface{}
	all        []models.Tag
	rejected   map[int]error
	lost       []string // the secrets of the connection that cannot be read
}

// Connection is the gateway's connection_config, with what "backup" changes of
// it while the backup is in use.
func (c *Config) Connection() map[string]interface{} { return c.connection }

// connect chooses between the two devices of a redundant pair.
func (c *Config) connect(backup bool) {
	c.connection = models.DeviceConnection(c.Gateway.ConnectionConfig, backup)
}

// backup is what is different on the second of a pair of redundant devices:
// {"host": "10.0.0.1", "backup": {"host": "10.0.0.2"}}.
func (c *Config) backup() map[string]interface{} {
	m, _ := c.Gateway.ConnectionConfig["backup"].(map[string]interface{})
	return m
}

// Reject marks a tag as one that cannot be read as it is configured. It is not
// scanned, and its quality says why.
func (c *Config) Reject(tag int, err error) {
	if c.rejected == nil {
		c.rejected = map[int]error{}
	}
	c.rejected[tag] = err
}

// Accepted are the tags that were not refused.
func (c *Config) Accepted() []*models.Tag {
	out := make([]*models.Tag, 0, len(c.Tags))
	for i := range c.Tags {
		if c.rejected[c.Tags[i].ID] == nil {
			out = append(out, &c.Tags[i])
		}
	}
	return out
}

// Tag finds a tag of the gateway, nil if it is not one.
func (c *Config) Tag(id int) *models.Tag {
	for i := range c.all {
		if c.all[i].ID == id {
			return &c.all[i]
		}
	}
	return nil
}
