package protocolserver

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/bacnet"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/opcuaserver"
)

// StatusKey is the Redis key where services/protocol-server publishes an
// organization's servers' status, every few seconds with a short expiry:
// no key means no server is running for it.
func StatusKey(orgID int) string { return "protocol_server:status:" + strconv.Itoa(orgID) }

// StatusTTL is how long a published status lives.
const StatusTTL = 30 * time.Second

// Status is an organization's servers as the service reports them.
type Status struct {
	OrgID     int          `json:"org_id"`
	Node      string       `json:"node"`
	Role      string       `json:"role"` // single, active or standby (internal/cluster)
	Points    int          `json:"points"`
	BACnet    BACnetStatus `json:"bacnet"`
	OPCUA     OPCUAStatus  `json:"opcua"`
	UpdatedAt time.Time    `json:"updated_at"`
}

// BACnetStatus is the BACnet device.
type BACnetStatus struct {
	Running bool                `json:"running"`
	Address string              `json:"address,omitempty"`
	Device  int                 `json:"device,omitempty"`
	Objects int                 `json:"objects"`
	Error   string              `json:"error,omitempty"`
	Stats   *bacnet.ServerStats `json:"stats,omitempty"`
}

// OPCUAStatus is the OPC UA endpoint.
type OPCUAStatus struct {
	Running    bool               `json:"running"`
	Endpoints  []string           `json:"endpoints,omitempty"`
	Thumbprint string             `json:"thumbprint,omitempty"`
	Variables  int                `json:"variables"`
	Error      string             `json:"error,omitempty"`
	Stats      *opcuaserver.Stats `json:"stats,omitempty"`
}

// WriteRequest is a write a protocol server hands to core-api
// (POST /api/protocol-servers/internal/write), which carries it out on the
// platform's write path.
type WriteRequest struct {
	OrgID    int         `json:"org_id"`
	TagID    int         `json:"tag_id"`
	Value    interface{} `json:"value"`
	Protocol string      `json:"protocol"` // bacnet or opcua
	// Client is who wrote: the BACnet client's address, or the OPC UA user
	// and address.
	Client string `json:"client"`
}

// UnmarshalJSON reads the request with its value whole: a 64-bit counter has
// more digits than a float64 holds.
func (r *WriteRequest) UnmarshalJSON(b []byte) error {
	type plain WriteRequest
	aux := struct {
		*plain
		Value json.RawMessage `json:"value"`
	}{plain: (*plain)(r)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	v, err := models.DecodeValue(aux.Value)
	r.Value = v
	return err
}

// Protocols the write request names.
const (
	ProtocolBACnet = "bacnet"
	ProtocolOPCUA  = "opcua"
)
