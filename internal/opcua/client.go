package opcua

import (
	"context"
	"fmt"
	"log"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/ua"
	"github.com/gopcua/opcua/uacp"
)

// Config holds the OPC UA client configuration
type Config struct {
	Endpoint string // e.g. "opc.tcp://192.168.1.10:4840"
	// SecurityMode: None, Sign, SignAndEncrypt or Auto (the most secure the
	// server offers). SecurityPolicy: e.g. Basic256Sha256,
	// Aes128_Sha256_RsaOaep; "" or Auto for the most secure with that mode.
	SecurityMode   string
	SecurityPolicy string
	Timeout        time.Duration
	AuthMode       string // "Anonymous", "Username", "Certificate"
	Username       string
	Password       string
	// CertFile/KeyFile: a client certificate the administrator supplies.
	// Otherwise Identity, the one the driver keeps for its gateway, is used.
	CertFile string
	KeyFile  string
	Identity *Identity
	// ApplicationURI must match the URI in the certificate.
	ApplicationURI string
	// The server's certificate, for a signed or encrypted channel:
	// ServerThumbprint pins it (SHA-1, as servers show it); otherwise
	// TrustServer, when set, decides (the driver trusts the first one it
	// sees and refuses a different one later). See CheckServerCertificate.
	ServerThumbprint string
	TrustServer      func(thumbprint string) error
	// Dialer opens the TCP connections; nil is an ordinary one.
	Dialer *net.Dialer
}

// dialOptions are the options every connection of the client is made with.
func (c *Config) dialOptions() []opcua.Option {
	if c.Dialer == nil {
		return nil
	}
	return []opcua.Option{opcua.Dialer(&uacp.Dialer{Dialer: c.Dialer, ClientACK: uacp.DefaultClientACK})}
}

// NodeInfo represents a browsed OPC UA node
type NodeInfo struct {
	NodeID        string `json:"node_id"`
	BrowseName    string `json:"name"`
	DisplayName   string `json:"display_name"`
	NodeClass     string `json:"node_class"` // "Object", "Variable", "Method"
	DataType      string `json:"data_type"`  // For Variable nodes: "Int32", "Float", "Boolean", "Double", "String"
	ChildrenCount int    `json:"children_count"`
}

// Client wraps the gopcua client with helper methods
type Client struct {
	config    Config
	client    *opcua.Client
	mu        sync.Mutex
	connected bool
}

// NewClient creates a new OPC UA client with the given configuration
func NewClient(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.SecurityMode == "" {
		cfg.SecurityMode = "None"
	}
	if cfg.SecurityPolicy == "" {
		cfg.SecurityPolicy = "None"
	}
	return &Client{
		config:    cfg,
		connected: false,
	}
}

// Connect establishes connection to the OPC UA server
func (c *Client) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.connected {
		return nil
	}

	// Close any leftover client from a previous connection so its monitor
	// goroutines (gopcua AutoReconnect) stop redialing and the old session
	// is released before we create a new client.
	if c.client != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		c.client.Close(closeCtx)
		closeCancel()
		c.client = nil
	}

	log.Printf("[OPC-UA] Connecting to %s (security %s/%s, auth %s)...", c.config.Endpoint,
		orDefault(c.config.SecurityMode, ModeNone), orDefault(c.config.SecurityPolicy, "None"), orDefault(c.config.AuthMode, "Anonymous"))

	if c.config.CertFile != "" && c.config.KeyFile != "" {
		id, err := LoadIdentityFiles(c.config.CertFile, c.config.KeyFile)
		if err != nil {
			return err
		}
		c.config.Identity = id
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.config.Timeout)
	defer cancel()

	// The endpoint decides the security: its policy, mode and server
	// certificate, and the PolicyID the user token must carry.
	endpoints, err := opcua.GetEndpoints(ctx, c.config.Endpoint, c.config.dialOptions()...)
	if err != nil {
		return fmt.Errorf("reading the endpoints of %s: %w", c.config.Endpoint, err)
	}
	ep, err := chooseEndpoint(endpoints, c.config.SecurityMode, c.config.SecurityPolicy, c.config.AuthMode)
	if err != nil {
		return err
	}
	log.Printf("[OPC-UA] Using endpoint %s, %s, %s (level %d)", ep.EndpointURL, ep.SecurityMode,
		strings.TrimPrefix(ep.SecurityPolicyURI, "http://opcfoundation.org/UA/SecurityPolicy#"), ep.SecurityLevel)
	if err = CheckServerCertificate(&c.config, ep); err != nil {
		return err
	}
	opts, err := sessionOptions(&c.config, ep)
	if err != nil {
		return err
	}

	client, err := opcua.NewClient(c.config.Endpoint, append(c.config.dialOptions(), opts...)...)
	if err != nil {
		return fmt.Errorf("failed to create OPC UA client: %w", err)
	}

	if err := client.Connect(ctx); err != nil {
		return fmt.Errorf("failed to connect to OPC UA server at %s: %w", c.config.Endpoint, err)
	}

	c.client = client
	c.connected = true
	log.Printf("[OPC-UA] Successfully connected to %s", c.config.Endpoint)
	return nil
}

// ConnectWithRetry attempts to connect with retry logic
func (c *Client) ConnectWithRetry(attempts int, interval time.Duration) error {
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := c.Connect(); err != nil {
			lastErr = err
			log.Printf("[OPC-UA] Connection attempt %d/%d failed: %v", i+1, attempts, err)
			if i < attempts-1 {
				time.Sleep(interval)
			}
			continue
		}
		return nil
	}
	return fmt.Errorf("failed to connect after %d attempts: %w", attempts, lastErr)
}

// Disconnect closes the connection to the OPC UA server
func (c *Client) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.client == nil {
		c.connected = false
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c.client.Close(ctx)
	c.client = nil
	c.connected = false
	log.Printf("[OPC-UA] Disconnected from %s", c.config.Endpoint)
}

// IsConnected returns whether the client is currently connected
func (c *Client) IsConnected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
}

// Browse navigates the OPC UA address space starting from the given node ID
// Returns the list of child nodes. Pass "i=84" for the root Objects folder.
func (c *Client) Browse(parentNodeID string) ([]NodeInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected || c.client == nil {
		return nil, fmt.Errorf("not connected to OPC UA server")
	}

	nodeID, err := ua.ParseNodeID(parentNodeID)
	if err != nil {
		return nil, fmt.Errorf("invalid node ID '%s': %w", parentNodeID, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.config.Timeout)
	defer cancel()

	// Browse request — get hierarchical references (children)
	browseReq := &ua.BrowseRequest{
		RequestHeader: &ua.RequestHeader{},
		NodesToBrowse: []*ua.BrowseDescription{
			{
				NodeID:          nodeID,
				BrowseDirection: ua.BrowseDirectionForward,
				ReferenceTypeID: ua.NewNumericNodeID(0, id.HierarchicalReferences),
				IncludeSubtypes: true,
				NodeClassMask:   uint32(ua.NodeClassObject | ua.NodeClassVariable | ua.NodeClassMethod),
				ResultMask:      uint32(ua.BrowseResultMaskAll),
			},
		},
	}

	browseResp, err := c.client.Browse(ctx, browseReq)
	if err != nil {
		c.handleConnectionError(err)
		return nil, fmt.Errorf("browse failed: %w", err)
	}

	if len(browseResp.Results) == 0 {
		return []NodeInfo{}, nil
	}

	result := browseResp.Results[0]
	if result.StatusCode != ua.StatusOK {
		return nil, fmt.Errorf("browse returned status: %v", result.StatusCode)
	}

	nodes := make([]NodeInfo, 0, len(result.References))
	for _, ref := range result.References {
		nodeInfo := NodeInfo{
			NodeID:      ref.NodeID.NodeID.String(),
			BrowseName:  ref.BrowseName.Name,
			DisplayName: ref.DisplayName.Text,
			NodeClass:   nodeClassToString(ref.NodeClass),
		}

		// For Variable nodes, try to read the data type
		if ref.NodeClass == ua.NodeClassVariable {
			nodeInfo.DataType = c.readDataType(ctx, ref.NodeID.NodeID)
		}

		// Count children for expandable UI
		nodeInfo.ChildrenCount = c.countChildren(ctx, ref.NodeID.NodeID)

		nodes = append(nodes, nodeInfo)
	}

	return nodes, nil
}

// ReadValue reads the current value of a node
func (c *Client) ReadValue(nodeID string) (interface{}, int, error) {
	v, q, _, err := c.ReadValueAt(nodeID)
	return v, q, err
}

// ReadValueAt reads the current value of a node with the server's
// SourceTimestamp: when the device (or the server on its behalf) last stamped
// the value. The time is zero when the server returned none.
func (c *Client) ReadValueAt(nodeID string) (interface{}, int, time.Time, error) {
	var none time.Time
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected || c.client == nil {
		return nil, 1, none, fmt.Errorf("not connected to OPC UA server")
	}

	nid, err := ua.ParseNodeID(nodeID)
	if err != nil {
		return nil, 1, none, fmt.Errorf("invalid node ID '%s': %w", nodeID, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.config.Timeout)
	defer cancel()

	req := &ua.ReadRequest{
		MaxAge:             2000,
		TimestampsToReturn: ua.TimestampsToReturnSource,
		NodesToRead: []*ua.ReadValueID{
			{
				NodeID:      nid,
				AttributeID: ua.AttributeIDValue,
			},
		},
	}

	resp, err := c.client.Read(ctx, req)
	if err != nil {
		c.handleConnectionError(err)
		return nil, 1, none, fmt.Errorf("read failed: %w", err)
	}

	if len(resp.Results) == 0 {
		return nil, 1, none, fmt.Errorf("no results returned")
	}

	result := resp.Results[0]

	// StatusBad* codes indicate a failed read. StatusUncertain* codes still
	// carry a usable value and are propagated with quality=1 (UNCERTAIN).
	if result.Status&ua.StatusBad == ua.StatusBad {
		return nil, 1, none, fmt.Errorf("read returned status: %v", result.Status)
	}

	// Quality: 0 = good, 1 = uncertain
	quality := 0
	if result.Status&ua.StatusUncertain == ua.StatusUncertain {
		quality = 1
	}

	if result.Value == nil {
		return nil, 1, none, fmt.Errorf("read returned nil value (status: %v)", result.Status)
	}

	src := none
	if result.EncodingMask&ua.DataValueSourceTimestamp != 0 && !result.SourceTimestamp.IsZero() {
		src = result.SourceTimestamp
	}
	return result.Value.Value(), quality, src, nil
}

// WriteValue writes a value to a node
func (c *Client) WriteValue(nodeID string, value interface{}, dataType string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected || c.client == nil {
		return fmt.Errorf("not connected to OPC UA server")
	}

	nid, err := ua.ParseNodeID(nodeID)
	if err != nil {
		return fmt.Errorf("invalid node ID '%s': %w", nodeID, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.config.Timeout)
	defer cancel()

	log.Printf("[OPC-UA WRITE] NodeID: %s, DatabaseType: %s, Value: %v (%T)", nodeID, dataType, value, value)

	// STRATEGY: Try multiple approaches to write the value, starting with most compatible

	// Whether this is a boolean write is decided below, once the node's
	// DataType is known: every JSON number arrives as float64, and treating
	// any number as a boolean wrote 1 for a setpoint of 42 to an Int16 node.
	var boolVal, isBool bool

	// Build a list of variants to try, in order of preference
	variantsToTry := []struct {
		name string
		variant *ua.Variant
		desc string
	}{}

	// First, read current value from server to understand its type
	readReq := &ua.ReadRequest{
		MaxAge: 2000,
		NodesToRead: []*ua.ReadValueID{
			{
				NodeID:      nid,
				AttributeID: ua.AttributeIDValue,
			},
		},
	}

	var serverType string
	readResp, err := c.client.Read(ctx, readReq)
	if err == nil && len(readResp.Results) > 0 {
		result := readResp.Results[0]
		if result.Status == ua.StatusOK && result.Value != nil {
			serverType = result.Value.Type().String()
			log.Printf("[OPC-UA WRITE] Current server value: Type=%s, Value=%v", serverType, result.Value.Value())
		}
	}

	// Read the DataType attribute
	opcuaType := c.readDataType(ctx, nid)
	log.Printf("[OPC-UA WRITE] Server DataType attribute: %s", opcuaType)
	boolVal, isBool = boolWrite(value, opcuaType, dataType)

	// Read the DataType NodeID for servers that require explicit type specification
	dataTypeNodeID := c.readDataTypeNodeID(ctx, nid)
	if dataTypeNodeID != nil {
		log.Printf("[OPC-UA WRITE] Server DataType NodeID: %s", dataTypeNodeID.String())
	}

	// Special handling for OpenPLC: try to use the exact variant type from the server
	// OpenPLC can be picky about the exact encoding of boolean values
	if isBool && readResp != nil && len(readResp.Results) > 0 {
		result := readResp.Results[0]
		if result.Status == ua.StatusOK && result.Value != nil {
			// Create a new variant with the same type as the server value
			// This preserves the exact encoding that OpenPLC expects
			serverVariant := result.Value
			log.Printf("[OPC-UA WRITE] Server variant type: %v, encoding mask: %v",
				serverVariant.Type(), serverVariant.EncodingMask())

			// Try writing with the same encoding as the server
			newVariant, _ := ua.NewVariant(boolVal)
			if newVariant != nil {
				// Try to match the server's encoding
				variantsToTry = append([]struct {
					name    string
					variant *ua.Variant
					desc    string
				}{
					{
						name:    "Boolean (server-matched)",
						variant: newVariant,
						desc:    "matched from server read",
					},
				}, variantsToTry...)
			}
		}
	}

	if isBool {
		// For boolean values, first try using the server's actual OPC UA type
		// This is the key fix for Boolean type mismatch
		if opcuaType != "" && opcuaType != "Unknown" && opcuaType != "Custom" {
			v, err := convertToVariantByOpcUaType(boolVal, opcuaType)
			if err == nil && v != nil {
				log.Printf("[OPC-UA WRITE] Using server type '%s' for boolean conversion", opcuaType)
				variantsToTry = append(variantsToTry,
					struct{ name string; variant *ua.Variant; desc string }{
						name: opcuaType, variant: v, desc: fmt.Sprintf("server type %s", opcuaType),
					},
				)
			}
		}

		// Fallback: try multiple numeric encodings for compatibility
		var int8Val int8
		if boolVal {
			int8Val = 1
		}

		var int16Val int16
		if boolVal {
			int16Val = 1
		}

		var int32Val int32
		if boolVal {
			int32Val = 1
		}

		var uint8Val uint8
		if boolVal {
			uint8Val = 1
		}

		var uint16Val uint16
		if boolVal {
			uint16Val = 1
		}

		var uint32Val uint32
		if boolVal {
			uint32Val = 1
		}

		// Add fallback variants (only if not already added by server type)
		variantsToTry = append(variantsToTry,
			struct{ name string; variant *ua.Variant; desc string }{
				name: "Boolean", variant: mustVariant(boolVal), desc: "native Go bool",
			},
			struct{ name string; variant *ua.Variant; desc string }{
				name: "Int16", variant: mustVariant(int16Val), desc: "signed 16-bit (0/1)",
			},
			struct{ name string; variant *ua.Variant; desc string }{
				name: "Int32", variant: mustVariant(int32Val), desc: "signed 32-bit (0/1)",
			},
			struct{ name string; variant *ua.Variant; desc string }{
				name: "SByte", variant: mustVariant(int8Val), desc: "signed 8-bit (0/1)",
			},
			struct{ name string; variant *ua.Variant; desc string }{
				name: "Byte", variant: mustVariant(uint8Val), desc: "unsigned 8-bit (0/1)",
			},
			struct{ name string; variant *ua.Variant; desc string }{
				name: "UInt16", variant: mustVariant(uint16Val), desc: "unsigned 16-bit (0/1)",
			},
			struct{ name string; variant *ua.Variant; desc string }{
				name: "UInt32", variant: mustVariant(uint32Val), desc: "unsigned 32-bit (0/1)",
			},
		)
	} else {
		// For non-boolean values, prefer OPC UA server type if available
		var v *ua.Variant
		var err error
		conversionType := dataType

		if opcuaType != "" && opcuaType != "Unknown" && opcuaType != "Custom" {
			// Use actual OPC UA type from server - this is the key fix for type mismatch
			v, err = convertToVariantByOpcUaType(value, opcuaType)
			conversionType = opcuaType
			log.Printf("[OPC-UA WRITE] Using server type '%s' for conversion (value: %v -> %T)",
				opcuaType, value, value)
		} else {
			// Fallback to database data type
			v, err = convertToVariant(value, dataType)
			log.Printf("[OPC-UA WRITE] Using database type '%s' for conversion (server type: %s)",
				dataType, opcuaType)
		}

		if err != nil {
			return fmt.Errorf("failed to convert value %v to type %s: %w", value, conversionType, err)
		}
		variantsToTry = append(variantsToTry,
			struct{ name string; variant *ua.Variant; desc string }{
				name: conversionType, variant: v, desc: fmt.Sprintf("server-type: %s", conversionType),
			},
		)
	}

	// Try each variant until one succeeds
	var lastErr error
	for i, vt := range variantsToTry {
		log.Printf("[OPC-UA WRITE] Attempt %d/%d: Trying %s (%s), Variant.Type=%v",
			i+1, len(variantsToTry), vt.name, vt.desc, vt.variant.Type())

		// Create DataValue with the variant
		// The mask says which fields are on the wire: without
		// DataValueValue the encoder leaves the value out, and the server
		// received a write with no value at all.
		dataValue := &ua.DataValue{
			EncodingMask: ua.DataValueValue,
			Value:        vt.variant,
		}

		req := &ua.WriteRequest{
			NodesToWrite: []*ua.WriteValue{
				{
					NodeID:      nid,
					AttributeID: ua.AttributeIDValue,
					Value:       dataValue,
				},
			},
		}

		resp, err := c.client.Write(ctx, req)
		if err != nil {
			lastErr = fmt.Errorf("write error with %s: %w", vt.name, err)
			log.Printf("[OPC-UA WRITE] Attempt %d failed: %v", i+1, err)
			continue
		}

		if len(resp.Results) > 0 {
			status := resp.Results[0]
			if status == ua.StatusOK {
				log.Printf("[OPC-UA WRITE] SUCCESS with %s type!", vt.name)
				return nil
			}
			lastErr = fmt.Errorf("write with %s returned status: %v", vt.name, status)
			log.Printf("[OPC-UA WRITE] Attempt %d failed with status: %v", i+1, status)
			continue
		}
	}

	// All attempts failed
	log.Printf("[OPC-UA WRITE] All %d attempts failed", len(variantsToTry))
	return lastErr
}

// mustVariant creates a variant, panicking on error (used when input is guaranteed valid)
func mustVariant(value interface{}) *ua.Variant {
	v, err := ua.NewVariant(value)
	if err != nil {
		// For our simple types, this should never fail
		return ua.MustVariant(value)
	}
	return v
}

// readDataType reads the DataType attribute of a variable node and returns a human-readable string
func (c *Client) readDataType(ctx context.Context, nodeID *ua.NodeID) string {
	req := &ua.ReadRequest{
		MaxAge: 2000,
		NodesToRead: []*ua.ReadValueID{
			{
				NodeID:      nodeID,
				AttributeID: ua.AttributeIDDataType,
			},
		},
	}

	resp, err := c.client.Read(ctx, req)
	if err != nil || len(resp.Results) == 0 {
		log.Printf("[OPC-UA DEBUG] Failed to read DataType for node %s: %v", nodeID.String(), err)
		return "Unknown"
	}

	result := resp.Results[0]
	if result.Status != ua.StatusOK || result.Value == nil {
		log.Printf("[OPC-UA DEBUG] DataType read status for node %s: %v", nodeID.String(), result.Status)
		return "Unknown"
	}

	dtNodeID, ok := result.Value.Value().(*ua.NodeID)
	if !ok {
		log.Printf("[OPC-UA DEBUG] DataType value for node %s is not a NodeID", nodeID.String())
		return "Unknown"
	}

	dataType := dataTypeNodeIDToString(dtNodeID)
	log.Printf("[OPC-UA DEBUG] Node %s has DataType: %s (NodeID: %s)", nodeID.String(), dataType, dtNodeID.String())
	return dataType
}

// readDataTypeNodeID reads the DataType attribute and returns the NodeID of the data type
// This is needed for some OPC UA servers that require explicit type specification in writes
func (c *Client) readDataTypeNodeID(ctx context.Context, nodeID *ua.NodeID) *ua.NodeID {
	req := &ua.ReadRequest{
		MaxAge: 2000,
		NodesToRead: []*ua.ReadValueID{
			{
				NodeID:      nodeID,
				AttributeID: ua.AttributeIDDataType,
			},
		},
	}

	resp, err := c.client.Read(ctx, req)
	if err != nil || len(resp.Results) == 0 {
		return nil
	}

	result := resp.Results[0]
	if result.Status != ua.StatusOK || result.Value == nil {
		return nil
	}

	dtNodeID, ok := result.Value.Value().(*ua.NodeID)
	if !ok {
		return nil
	}

	return dtNodeID
}

// countChildren performs a quick browse to count child references
func (c *Client) countChildren(ctx context.Context, nodeID *ua.NodeID) int {
	browseReq := &ua.BrowseRequest{
		RequestHeader: &ua.RequestHeader{},
		NodesToBrowse: []*ua.BrowseDescription{
			{
				NodeID:          nodeID,
				BrowseDirection: ua.BrowseDirectionForward,
				ReferenceTypeID: ua.NewNumericNodeID(0, id.HierarchicalReferences),
				IncludeSubtypes: true,
				NodeClassMask:   uint32(ua.NodeClassObject | ua.NodeClassVariable),
				ResultMask:      uint32(ua.BrowseResultMaskNodeClass),
			},
		},
	}

	browseResp, err := c.client.Browse(ctx, browseReq)
	if err != nil || len(browseResp.Results) == 0 {
		return 0
	}

	return len(browseResp.Results[0].References)
}

// handleConnectionError marks the client as disconnected on connection errors.
// It also closes the underlying gopcua client so its monitor goroutines stop
// redialing and the session is released (a new client is created on Connect).
// Callers must hold c.mu.
func (c *Client) handleConnectionError(err error) {
	if err != nil {
		log.Printf("[OPC-UA] Connection error: %v, marking as disconnected", err)
		c.connected = false
		if c.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			c.client.Close(ctx)
			cancel()
			c.client = nil
		}
	}
}

// nodeClassToString converts a NodeClass enum to a human-readable string
func nodeClassToString(nc ua.NodeClass) string {
	switch nc {
	case ua.NodeClassObject:
		return "Object"
	case ua.NodeClassVariable:
		return "Variable"
	case ua.NodeClassMethod:
		return "Method"
	case ua.NodeClassObjectType:
		return "ObjectType"
	case ua.NodeClassVariableType:
		return "VariableType"
	case ua.NodeClassReferenceType:
		return "ReferenceType"
	case ua.NodeClassDataType:
		return "DataType"
	case ua.NodeClassView:
		return "View"
	default:
		return "Unknown"
	}
}

// dataTypeNodeIDToString maps well-known OPC UA data type node IDs to strings
func dataTypeNodeIDToString(nodeID *ua.NodeID) string {
	if nodeID.Namespace() != 0 {
		return "Custom"
	}
	switch nodeID.IntID() {
	case id.Boolean:
		return "Boolean"
	case id.SByte:
		return "SByte"
	case id.Byte:
		return "Byte"
	case id.Int16:
		return "Int16"
	case id.UInt16:
		return "UInt16"
	case id.Int32:
		return "Int32"
	case id.UInt32:
		return "UInt32"
	case id.Int64:
		return "Int64"
	case id.UInt64:
		return "UInt64"
	case id.Float:
		return "Float"
	case id.Double:
		return "Double"
	case id.String:
		return "String"
	case id.DateTime:
		return "DateTime"
	case id.ByteString:
		return "ByteString"
	default:
		return fmt.Sprintf("TypeID_%d", nodeID.IntID())
	}
}

// convertToVariant converts a Go value to an OPC UA Variant based on data type
func convertToVariant(value interface{}, dataType string) (*ua.Variant, error) {
	switch dataType {
	case "BOOL":
		b, ok := toBool(value)
		if !ok {
			return nil, fmt.Errorf("cannot convert %v to bool", value)
		}
		return ua.NewVariant(b)
	case "INT":
		if f, ok := value.(float64); ok {
			if err := wholeIn(f, math.MinInt16, math.MaxInt16, "INT"); err != nil {
				return nil, err
			}
		}
		n, ok := toInt16(value)
		if !ok {
			return nil, fmt.Errorf("cannot convert %v to int16", value)
		}
		return ua.NewVariant(n)
	case "DINT":
		if f, ok := value.(float64); ok {
			if err := wholeIn(f, math.MinInt32, math.MaxInt32, "DINT"); err != nil {
				return nil, err
			}
		}
		n, ok := toInt32(value)
		if !ok {
			return nil, fmt.Errorf("cannot convert %v to int32", value)
		}
		return ua.NewVariant(n)
	case "REAL":
		f, ok := toFloat32(value)
		if !ok {
			return nil, fmt.Errorf("cannot convert %v to float32", value)
		}
		return ua.NewVariant(f)
	case "STRING":
		s := fmt.Sprintf("%v", value)
		return ua.NewVariant(s)
	default:
		return ua.NewVariant(value)
	}
}

// convertToVariantByOpcUaType converts a value to an OPC UA Variant based on the exact OPC UA data type
// This is useful when the server has specific type requirements (e.g., OpenPLC)
// IMPORTANT: JSON numbers are always float64, so we need to convert them to the correct type
func convertToVariantByOpcUaType(value interface{}, opcuaType string) (*ua.Variant, error) {
	// Check if value is actually a bool (not a number that could be converted to bool)
	_, isActualBool := value.(bool)

	// Helper to convert float64 (from JSON) to numeric types
	toFloat64Val := func(v interface{}) (float64, bool) {
		switch val := v.(type) {
		case float64:
			return val, true
		case float32:
			return float64(val), true
		case int:
			return float64(val), true
		case int64:
			return float64(val), true
		case int32:
			return float64(val), true
		case int16:
			return float64(val), true
		case int8:
			return float64(val), true
		case uint:
			return float64(val), true
		case uint64:
			return float64(val), true
		case uint32:
			return float64(val), true
		case uint16:
			return float64(val), true
		case uint8:
			return float64(val), true
		case string:
			// "42" typed in a form or a CLI: a number, not a String variant
			// the server rejects with BadTypeMismatch.
			f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
			return f, err == nil
		default:
			return 0, false
		}
	}

	switch opcuaType {
	case "Boolean":
		if isActualBool {
			return ua.NewVariant(value.(bool))
		}
		if b, ok := boolFromValue(value); ok {
			return ua.NewVariant(b)
		}
		return nil, fmt.Errorf("cannot convert %v to Boolean", value)

	case "SByte": // Signed 8-bit integer (-128 to 127)
		// Try numeric conversion first (for JSON float64 values)
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, math.MinInt8, math.MaxInt8, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(int8(f))
		}
		// Then try bool conversion
		if isActualBool {
			var val int8
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "Byte": // Unsigned 8-bit integer (0 to 255)
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, 0, math.MaxUint8, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(uint8(f))
		}
		if isActualBool {
			var val uint8
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "Int16", "Int16[]":
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, math.MinInt16, math.MaxInt16, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(int16(f))
		}
		if isActualBool {
			var val int16
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "UInt16", "UInt16[]":
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, 0, math.MaxUint16, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(uint16(f))
		}
		if isActualBool {
			var val uint16
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "Int32", "Int32[]", "Int":
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, math.MinInt32, math.MaxInt32, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(int32(f))
		}
		if isActualBool {
			var val int32
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "UInt32", "UInt32[]":
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, 0, math.MaxUint32, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(uint32(f))
		}
		if isActualBool {
			var val uint32
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "Int64", "Int64[]":
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, math.MinInt64, math.MaxInt64, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(int64(f))
		}
		if isActualBool {
			var val int64
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "UInt64", "UInt64[]":
		if f, ok := toFloat64Val(value); ok {
			if err := wholeIn(f, 0, math.MaxUint64, opcuaType); err != nil {
				return nil, err
			}
			return ua.NewVariant(uint64(f))
		}
		if isActualBool {
			var val uint64
			if value.(bool) {
				val = 1
			}
			return ua.NewVariant(val)
		}
		return ua.NewVariant(value)

	case "Float", "Float[]":
		f64, ok := toFloat64Val(value)
		if ok && (math.Abs(f64) > math.MaxFloat32) {
			return nil, fmt.Errorf("%v is out of range for Float", value)
		}
		f := float32(f64)
		if !ok {
			return nil, fmt.Errorf("cannot convert %v to float32", value)
		}
		return ua.NewVariant(f)

	case "Double", "Double[]":
		f, ok := toFloat64Val(value)
		if !ok {
			return nil, fmt.Errorf("cannot convert %v to float64", value)
		}
		return ua.NewVariant(f)

	case "String":
		s := fmt.Sprintf("%v", value)
		return ua.NewVariant(s)

	default:
		// Fallback to standard conversion
		return ua.NewVariant(value)
	}
}

// MapOpcUaDataTypeToTagDataType converts OPC UA data type names to our system data types
func MapOpcUaDataTypeToTagDataType(opcuaType string) string {
	switch opcuaType {
	case "Boolean":
		return "BOOL"
	case "Int16", "UInt16", "SByte", "Byte":
		return "INT"
	case "Int32", "UInt32":
		return "DINT"
	case "Float":
		return "REAL"
	case "Double":
		return "REAL"
	case "String", "ByteString", "DateTime":
		return "STRING"
	default:
		return "REAL" // safe default
	}
}

// boolWrite decides whether a write is boolean and with which value: a Go
// bool always is; a number or "true"/"1" only when the node is Boolean (or,
// with its type unreadable, the tag is BOOL). A number for any other node is
// a number.
func boolWrite(value interface{}, opcuaType, tagType string) (bool, bool) {
	if b, ok := value.(bool); ok {
		return b, true
	}
	known := opcuaType != "" && opcuaType != "Unknown" && opcuaType != "Custom"
	if opcuaType == "Boolean" || (!known && tagType == "BOOL") {
		return boolFromValue(value)
	}
	return false, false
}

// boolFromValue reads a bool from a bool, a number (0 false, else true) or a
// string such as "true", "0", "1".
func boolFromValue(value interface{}) (bool, bool) {
	switch v := value.(type) {
	case bool:
		return v, true
	case float64:
		return v != 0, true
	case int:
		return v != 0, true
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		return b, err == nil
	}
	return false, false
}

// wholeIn refuses what an integer node cannot hold: a fraction (3.7 would be
// written as 3) or a value outside its range (40000 to Int16 wraps to -25536).
func wholeIn(f, lo, hi float64, typ string) error {
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return fmt.Errorf("%v is not a whole number, as %s requires", f, typ)
	}
	if f < lo || f > hi {
		return fmt.Errorf("%v is out of range for %s (%v..%v)", f, typ, lo, hi)
	}
	return nil
}

// Helper type conversion functions
func toBool(v interface{}) (bool, bool) {
	switch val := v.(type) {
	case bool:
		return val, true
	case float64:
		return val != 0, true
	case int:
		return val != 0, true
	default:
		return false, false
	}
}

func toInt16(v interface{}) (int16, bool) {
	switch val := v.(type) {
	case float64:
		return int16(val), true
	case int:
		return int16(val), true
	case int16:
		return val, true
	default:
		return 0, false
	}
}

func toInt32(v interface{}) (int32, bool) {
	switch val := v.(type) {
	case float64:
		return int32(val), true
	case int:
		return int32(val), true
	case int32:
		return val, true
	default:
		return 0, false
	}
}

func toFloat32(v interface{}) (float32, bool) {
	switch val := v.(type) {
	case float64:
		return float32(val), true
	case float32:
		return val, true
	case int:
		return float32(val), true
	default:
		return 0, false
	}
}

func toFloat64(v interface{}) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, true
	case float32:
		return float64(val), true
	case int:
		return float64(val), true
	case int32:
		return float64(val), true
	case int16:
		return float64(val), true
	default:
		return 0, false
	}
}
