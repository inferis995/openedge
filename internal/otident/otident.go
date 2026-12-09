// Package otident is the "identify" step of the drivers (docs/modules/OT_ASSETS.md):
// on request, a driver reads what a device says about itself — vendor,
// model, order number, firmware and hardware versions, serial number — with
// the protocol's own read-only identification service, and records it in
// ot_identity_reads, where the OT asset inventory picks it up.
//
// It is off by default per gateway (ot_identify_settings, switched on by an
// administrator in the inventory's settings); core-api only asks a driver
// whose gateway has it on, and the driver answers at most once per
// MinInterval whatever it is asked. Nothing here writes to a device or
// scans a network: each read is one of a handful of requests to the device
// the gateway already talks to.
//
//	S7            SZL 0x0011 (module identification: order number, hardware,
//	              firmware) and 0x001C (component identification: names,
//	              serial number)
//	EtherNet/IP   the identity object (class 1): vendor, product, revision, serial
//	BACnet        the device object: vendor-name, model-name,
//	              firmware-revision, application-software-version, …
//	SNMP          system group (sysDescr, sysObjectID, sysName) and
//	              ENTITY-MIB of entity 1 (model, serial, firmware, software)
//	OPC UA        the server's BuildInfo (manufacturer, product, version, build)
//	Modbus TCP    Read Device Identification (function 43 / MEI 14), basic
//	              and regular objects, when the device supports it
package otident

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// MinInterval is the shortest time between two identity reads of one
// gateway, however often a driver is asked.
const MinInterval = time.Minute

// Timeout bounds one identity read.
const Timeout = 30 * time.Second

// Topic is where core-api asks a gateway's driver for an identity read.
func Topic(gatewayID int) string { return fmt.Sprintf("sys/identify/%d", gatewayID) }

// Identity is what a device said about itself. Every field is optional.
type Identity struct {
	// DeviceKey tells the devices of one gateway apart ("" for the device
	// the gateway talks to; "bacnet:1001" for a BACnet device instance).
	DeviceKey     string `json:"device_key"`
	Protocol      string `json:"protocol"`
	Address       string `json:"address,omitempty"`
	Vendor        string `json:"vendor,omitempty"`
	Model         string `json:"model,omitempty"`
	ProductFamily string `json:"product_family,omitempty"`
	OrderNumber   string `json:"order_number,omitempty"`
	Firmware      string `json:"firmware,omitempty"`
	Hardware      string `json:"hardware,omitempty"`
	Serial        string `json:"serial,omitempty"`
	Name          string `json:"name,omitempty"`
	Description   string `json:"description,omitempty"`
	Location      string `json:"location,omitempty"`
	// Raw keeps the values as read, by the protocol's own names.
	Raw map[string]string `json:"raw,omitempty"`
	// Err is a read that failed for this device (the others may have worked).
	Err string `json:"error,omitempty"`
}

// Empty reports whether the read gave nothing that identifies a device.
func (id *Identity) Empty() bool {
	return id.Vendor == "" && id.Model == "" && id.OrderNumber == "" && id.Firmware == "" && id.Serial == "" && id.Name == ""
}

// Clean trims every field and drops control characters a device pads its
// strings with.
func (id *Identity) Clean() {
	for _, p := range []*string{&id.Vendor, &id.Model, &id.ProductFamily, &id.OrderNumber, &id.Firmware, &id.Hardware,
		&id.Serial, &id.Name, &id.Description, &id.Location} {
		*p = CleanText(*p)
	}
	for k, v := range id.Raw {
		id.Raw[k] = CleanText(v)
	}
}

// CleanText trims a device string: NULs, spaces and control characters.
func CleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// Save records the identities read for a gateway, replacing earlier reads
// of the same devices. An error with no identity is recorded on the
// gateway's own device key ("").
func Save(ctx context.Context, db *sql.DB, gatewayID int, protocol string, ids []Identity, readErr error) error {
	if len(ids) == 0 {
		msg := "no identity"
		if readErr != nil {
			msg = readErr.Error()
		}
		ids = []Identity{{Protocol: protocol, Err: msg}}
	}
	for i := range ids {
		id := &ids[i]
		id.Clean()
		if id.Protocol == "" {
			id.Protocol = protocol
		}
		doc, _ := json.Marshal(id)
		if _, err := db.ExecContext(ctx, `INSERT INTO ot_identity_reads (gateway_id, device_key, protocol, address, identity, error, read_at)
			VALUES ($1, $2, $3, $4, $5, $6, NOW())
			ON CONFLICT (gateway_id, device_key) DO UPDATE SET protocol = EXCLUDED.protocol, address = EXCLUDED.address,
				identity = CASE WHEN EXCLUDED.error <> '' AND EXCLUDED.identity = '{}'::jsonb THEN ot_identity_reads.identity ELSE EXCLUDED.identity END,
				error = EXCLUDED.error, read_at = EXCLUDED.read_at`,
			gatewayID, id.DeviceKey, id.Protocol, id.Address, doc, id.Err); err != nil {
			return err
		}
	}
	return nil
}

// Reader reads the identity of a gateway's device(s). It is called with
// a deadline and must only read.
type Reader func(ctx context.Context) ([]Identity, error)

// Handler answers the requests of one gateway: it runs read at most once
// per MinInterval (a request in between is dropped), never two at once, and
// saves what it read.
type Handler struct {
	DB        *sql.DB
	GatewayID int
	Protocol  string
	Read      Reader
	LogPrefix string

	mu      sync.Mutex
	running bool
	last    time.Time
	now     func() time.Time
}

// OnMessage is the MQTT callback: it starts a read in the background.
func (h *Handler) OnMessage(_ string, _ []byte) {
	if !h.begin() {
		return
	}
	go func() {
		defer h.end()
		ctx, cancel := context.WithTimeout(context.Background(), Timeout)
		defer cancel()
		ids, err := h.Read(ctx)
		if serr := Save(ctx, h.DB, h.GatewayID, h.Protocol, ids, err); serr != nil {
			log.Printf("%s identity: %v", h.LogPrefix, serr)
			return
		}
		log.Printf("%s identity read: %d device(s)%s", h.LogPrefix, len(ids), errSuffix(err))
	}()
}

func errSuffix(err error) string {
	if err == nil {
		return ""
	}
	return ", " + err.Error()
}

// begin reports whether a read may start now.
func (h *Handler) begin() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now
	if h.now != nil {
		now = h.now
	}
	if h.running || (!h.last.IsZero() && now().Sub(h.last) < MinInterval) {
		return false
	}
	h.running, h.last = true, now()
	return true
}

func (h *Handler) end() {
	h.mu.Lock()
	h.running = false
	h.mu.Unlock()
}
