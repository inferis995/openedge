package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
	"github.com/spf13/cobra"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Start MCP server for AI agent integration (stdio, or Streamable HTTP with --http)",
	Long: `Start an MCP (Model Context Protocol) server.

Two transports, same tools.

STDIO (default) — a local process, one identity, taken from the environment.
The server reads JSON-RPC 2.0 messages from stdin, one per line (a
Content-Length header is accepted too), and writes one JSON message per line
to stdout, as the MCP stdio transport requires. All logging goes to stderr.

  {
    "mcpServers": {
      "openedge": {
        "command": "openedge",
        "args": ["mcp"],
        "env": {
          "OPENEDGE_URL": "https://app.yourdomain.com",
          "OPENEDGE_TOKEN": "eyJ...",
          "OPENEDGE_ORG_ID": "1"
        }
      }
    }
  }

HTTP (--http) — a shared server, one identity per request, taken from the
caller's bearer token. This is the transport a remote MCP client needs.

  openedge mcp --http 127.0.0.1:9090 --url https://app.yourdomain.com

  claude mcp add --transport http openedge http://127.0.0.1:9090/mcp \
    --header "Authorization: Bearer eyJ..."

Add --auth-server to advertise an OAuth authorization server instead, so
clients sign in rather than carrying a token you pasted for them.

CODE MODE (the default) — two tools, search and execute, instead of one per
operation: the agent finds what it needs and calls it from a JavaScript
script that filters the data on the server. About 650 tokens of tool
definitions instead of about 50,000. execute is read-only unless the server
is started with --code-allow-writes. --mode tools offers one tool per
operation instead, --mode all both sets.`,
	Run: runMCPServer,
}

// ---- JSON-RPC 2.0 types -------------------------------------------------------

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id"`
	Result  interface{} `json:"result,omitempty"`
	Error   *rpcError   `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ---- MCP protocol types -------------------------------------------------------

type mcpInitResult struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Capabilities    mcpCapabilities `json:"capabilities"`
	ServerInfo      mcpServerInfo   `json:"serverInfo"`
	Instructions    string          `json:"instructions,omitempty"`
}

// mcpCapabilities: an empty object is how a capability is declared, so these
// must not be omitempty (an empty map would vanish and, with it, the
// declaration: clients then never ask for the prompts).
type mcpCapabilities struct {
	Tools   map[string]interface{} `json:"tools"`
	Prompts map[string]interface{} `json:"prompts"`
}

// mcpDiscoverResult answers server/discover (protocol 2026-07-28), which a
// server MUST implement and a stdio client sends first to tell a stateless
// server from one that still wants the initialize handshake.
type mcpDiscoverResult struct {
	SupportedVersions []string               `json:"supportedVersions"`
	Capabilities      mcpCapabilities        `json:"capabilities"`
	Meta              map[string]interface{} `json:"_meta"`
	Instructions      string                 `json:"instructions,omitempty"`
	TTLMs             int64                  `json:"ttlMs"`
	CacheScope        string                 `json:"cacheScope"`
}

type mcpServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type mcpTool struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	InputSchema interface{}         `json:"inputSchema"`
	Annotations *mcpToolAnnotations `json:"annotations,omitempty"`
}

// mcpToolAnnotations follows the MCP tool-annotations schema: hints a client
// uses to decide whether a call needs confirmation. Everything here touches a
// live plant through the API, so openWorldHint is always true.
type mcpToolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

// annotateTool derives hints from the tool verb. Reads are safe to run freely;
// deletes, writes to the plant, restarts and downlinks change the world and
// must be confirmed. Creates/updates are world-changing but not destructive.
func annotateTool(name string) *mcpToolAnnotations {
	t := true
	a := &mcpToolAnnotations{OpenWorldHint: &t}
	verb := name
	if j := strings.Index(name, "_"); j > 0 {
		verb = name[:j]
	}
	switch {
	case readOnlyTools[name]:
		verb = "get"
	case plantWrite[name]:
		verb = "write"
	}
	switch verb {
	case "list", "get", "check", "detect", "test", "verify", "preview", "browse":
		if notReadOnly[name] {
			break
		}
		a.ReadOnlyHint = &t
		a.IdempotentHint = &t
	case "delete", "write", "fleet", "send", "release", "void":
		f := false
		a.DestructiveHint = &t
		a.IdempotentHint = &f
	}
	return a
}

// notReadOnly names the tools whose verb says "read" but which act on the
// world: they must not be annotated read-only, and code mode treats them as
// writes.
var notReadOnly = map[string]bool{
	"test_siem_destination":     true, // sends an event to the SIEM
	"test_erp_connector":        true, // signs in to the ERP with the stored credentials
	"get_nis2_registers_report": true, // puts the report in the archive
}

// plantWrite names the tools that act on the plant at once though their verb
// does not say so: they are annotated as a write to it.
var plantWrite = map[string]bool{
	"activate_scene":      true,
	"confirm_batch_phase": true, // the next phase writes its values
	"override_schedule":   true,
	"set_bacnet_schedule": true,
	"set_resource_mode":   true,
}

type mcpToolsListResult struct {
	Tools []mcpTool `json:"tools"`
	// CacheableResult (2026-07-28). The list depends on the server's flags, not
	// on the caller, but it is answered behind the caller's credential: private.
	TTLMs      int64  `json:"ttlMs,omitempty"`
	CacheScope string `json:"cacheScope,omitempty"`
}

// listTTLMs is how long a client may keep tools/list and prompts/list: they
// change only when the server is upgraded or restarted with other flags.
const listTTLMs = int64(time.Hour / time.Millisecond)

type mcpCallParams struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpCallResult struct {
	Content []mcpContent `json:"content"`
	// IsError marks a tool execution error (an API refusal, a bad argument):
	// the model reads it and can correct itself. Without it the error text
	// looks like a successful result.
	IsError bool `json:"isError,omitempty"`
}

// ---- Server -------------------------------------------------------------------

type mcpServer struct {
	client      *api.Client
	reader      *bufio.Reader
	writer      *bufio.Writer
	initialized bool

	// mode is which tools the server offers: "tools" (one per operation),
	// "code" (search + execute, see mcp_code.go) or "all".
	mode string
	// codeAllowWrites lets execute call tools that change the plant. Off by
	// default: inside execute the client cannot see, or confirm, each call.
	codeAllowWrites bool
	// inScript: the answer goes to a script of execute, not to the model.
	inScript bool

	// Set when the core API refused the caller's token. Over stdio this is
	// nothing but a failed call; over HTTP it is the one failure the client can
	// act on, by refreshing its token, so the transport turns it into a 401.
	upstreamUnauthorized bool
}

func runMCPServer(cmd *cobra.Command, args []string) {
	// MCP server: ALL logging to stderr, stdout is for protocol only
	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ltime | log.Lmsgprefix)
	log.SetPrefix("[openedge-mcp] ")

	mode, allowWrites, err := mcpModeSettings()
	if err != nil {
		log.Fatal(err)
	}

	if flagMCPHTTP != "" {
		runMCPOverHTTP(flagMCPHTTP, mode, allowWrites)
		return
	}

	client, _ := getMCPClient()

	srv := &mcpServer{
		client:          client,
		reader:          bufio.NewReader(os.Stdin),
		writer:          bufio.NewWriter(os.Stdout),
		mode:            mode,
		codeAllowWrites: allowWrites,
	}
	log.Printf("tools mode: %s (execute may write: %v)", mode, allowWrites)

	log.Println("OpenEdge MCP server started, waiting for messages...")
	srv.serve()
}

// getMCPClient builds the API client for the MCP server. It also returns the
// configured organization, which the HTTP transport needs separately: there it
// is only a default, applied when the caller names none.
func getMCPClient() (*api.Client, int) {
	cfg := settings()
	if cfg.URL == "" {
		log.Println("Warning: OPENEDGE_URL not set. Tool calls will fail.")
	}

	// Marked as the MCP server: the core API refuses any electronic
	// signature on its requests.
	return api.NewWithOptions(cfg.URL, cfg.Token, cfg.OrgID, cfg.Insecure).AsClient("mcp"), cfg.OrgID
}

func (s *mcpServer) serve() {
	for {
		req, err := s.readMessage()
		if err != nil {
			if err == io.EOF {
				log.Println("stdin closed, shutting down")
				return
			}
			log.Printf("read error: %v", err)
			return
		}

		resp := s.handle(req)
		// A notification (no id) MUST NOT be answered: a reply with a null id
		// is an invalid message to a conforming client.
		if req.ID == nil {
			continue
		}
		if err := s.writeMessage(resp); err != nil {
			log.Printf("write error: %v", err)
			return
		}
	}
}

// readMessage reads a Content-Length framed JSON-RPC message.
// Falls back to bare newline-delimited JSON if no Content-Length header.
func (s *mcpServer) readMessage() (*jsonRPCRequest, error) {
	// Try to read a line to peek at whether it's Content-Length framed or bare JSON
	line, err := s.reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSpace(line)

	var body []byte

	if strings.HasPrefix(line, "Content-Length:") {
		// Parse Content-Length
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid Content-Length header: %q", line)
		}
		length, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			return nil, fmt.Errorf("invalid Content-Length value: %w", err)
		}

		// Read remaining headers until blank line
		for {
			hdr, err := s.reader.ReadString('\n')
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(hdr) == "" {
				break
			}
		}

		// Read exactly length bytes
		body = make([]byte, length)
		if _, err := io.ReadFull(s.reader, body); err != nil {
			return nil, fmt.Errorf("read body: %w", err)
		}
	} else if strings.HasPrefix(line, "{") {
		// Bare JSON (newline delimited)
		body = []byte(line)
	} else if line == "" {
		// Empty line, try again recursively
		return s.readMessage()
	} else {
		return nil, fmt.Errorf("unexpected input: %q", line)
	}

	var req jsonRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, fmt.Errorf("parse JSON-RPC: %w", err)
	}
	return &req, nil
}

// writeMessage writes one JSON-RPC message on one line. The MCP stdio
// transport delimits messages by newlines; a Content-Length header (the LSP
// framing this server once used) is read by no MCP client, which then never
// sees the end of the first reply. json.Marshal escapes control characters
// inside strings, so the encoded message never contains a raw newline.
func (s *mcpServer) writeMessage(resp *jsonRPCResponse) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	if _, err := s.writer.Write(data); err != nil {
		return err
	}
	if err := s.writer.WriteByte('\n'); err != nil {
		return err
	}
	return s.writer.Flush()
}

func (s *mcpServer) errResponse(id interface{}, code int, message string) *jsonRPCResponse {
	return &jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	}
}

func (s *mcpServer) okResponse(id interface{}, result interface{}) *jsonRPCResponse {
	return &jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

func (s *mcpServer) handle(req *jsonRPCRequest) *jsonRPCResponse {
	resp := s.dispatch(req)
	if resp != nil && resp.Result != nil {
		resp.Result = withResultType(resp.Result)
	}
	return resp
}

// withResultType adds resultType "complete" to a result object. Required on
// every result from protocol 2026-07-28; older clients ignore the field.
func withResultType(result interface{}) interface{} {
	data, err := json.Marshal(result)
	if err != nil {
		return result
	}
	var m map[string]interface{}
	if json.Unmarshal(data, &m) != nil || m == nil {
		return result
	}
	if _, has := m["resultType"]; !has {
		m["resultType"] = "complete"
	}
	return m
}

func (s *mcpServer) dispatch(req *jsonRPCRequest) *jsonRPCResponse {
	log.Printf("→ method=%s id=%v", req.Method, req.ID)

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "initialized", "notifications/initialized":
		// A notification carries no id and deserves no reply. Over stdio we
		// answer anyway, because a client that framed it as a request would
		// otherwise block; the HTTP transport drops the reply itself, where
		// the rule is enforced by the status code.
		s.initialized = true
		return s.okResponse(req.ID, map[string]interface{}{})
	// The MCP spec spells this method with two l's; it is a wire constant, not
	// our prose, so the linter's preference does not apply.
	case "notifications/cancelled": //nolint:misspell
		// Tool calls run to completion here, so there is nothing to cancel.
		return s.okResponse(req.ID, map[string]interface{}{})
	case "server/discover":
		return s.handleDiscover(req)
	case "tools/list":
		return s.handleToolsList(req)
	case "tools/call":
		return s.handleToolsCall(req)
	case "prompts/list":
		return s.handlePromptsList(req)
	case "prompts/get":
		return s.handlePromptsGet(req)
	case "ping":
		return s.okResponse(req.ID, map[string]interface{}{})
	default:
		log.Printf("unknown method: %s", req.Method)
		return s.errResponse(req.ID, -32601, "method not found: "+req.Method)
	}
}

// supportedProtocolVersions lists the MCP revisions this server speaks, newest
// first. The HTTP transport was introduced in 2025-03-26, so a server that only
// ever answered "2024-11-05" would tell a modern client to expect stdio.
// supportedProtocolVersions lists the MCP revisions this server speaks, newest
// first. 2026-07-28 is stateless (no initialize handshake, no sessions) and
// supports full JSON Schema 2020-12 in tool schemas; this server never gated
// calls on the handshake, so it already behaves statelessly.
var supportedProtocolVersions = []string{"2026-07-28", "2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// negotiateProtocol echoes the client's requested revision when we speak it,
// and otherwise names the newest one we do — which is what the client needs in
// order to decide whether it can continue.
func negotiateProtocol(params json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(params) > 0 {
		_ = json.Unmarshal(params, &p)
	}
	for _, v := range supportedProtocolVersions {
		if p.ProtocolVersion == v {
			return v
		}
	}
	return supportedProtocolVersions[0]
}

var mcpServerIdentity = mcpServerInfo{Name: "openedge", Version: "1.2.0"}

func mcpServerCapabilities() mcpCapabilities {
	return mcpCapabilities{
		Tools:   map[string]interface{}{},
		Prompts: map[string]interface{}{},
	}
}

func (s *mcpServer) handleInitialize(req *jsonRPCRequest) *jsonRPCResponse {
	s.initialized = true
	return s.okResponse(req.ID, mcpInitResult{
		ProtocolVersion: negotiateProtocol(req.Params),
		Capabilities:    mcpServerCapabilities(),
		ServerInfo:      mcpServerIdentity,
		Instructions:    s.instructions(),
	})
}

func (s *mcpServer) handleDiscover(req *jsonRPCRequest) *jsonRPCResponse {
	return s.okResponse(req.ID, mcpDiscoverResult{
		SupportedVersions: supportedProtocolVersions,
		Capabilities:      mcpServerCapabilities(),
		Meta:              map[string]interface{}{"io.modelcontextprotocol/serverInfo": mcpServerIdentity},
		Instructions:      s.instructions(),
		TTLMs:             listTTLMs,
		CacheScope:        "private",
	})
}

// instructions is the guidance a client puts in front of the model once, in
// place of repeating it in every tool description.
func (s *mcpServer) instructions() string {
	text := "OpenEdge industrial IoT platform: plants, gateways, tags, alarms, history, MES, CMMS, energy, compliance. " +
		"Organization: every organization-scoped tool takes an optional org_id, sent as X-Organization-ID; " +
		"without it the server's default organization applies. A global admin has no organization of its own: " +
		"call list_organizations first and always pass org_id, otherwise some endpoints answer for every " +
		"organization and others refuse. Quality is one scale: good (0), uncertain (1: an old or held value), bad (2: no usable value, a gap in the " +
		"history); only a good value is said to be good. Times are ISO 8601 with their offset, days are the plant's. " +
		"Averages over time come from query_history and analyze_history, weighted by time: never average rows yourself. " +
		"The agent never signs: electronic signatures are refused to this client."
	if s.mode == mcpModeCode || s.mode == mcpModeAll {
		text += " Code mode: call search to find the operations you need (by keywords, or with JavaScript over " +
			"the catalog), then execute to run JavaScript that calls them with openedge.call(name, args) and " +
			"returns only what you need. Prefer one execute that filters and aggregates over many calls."
		if !s.codeAllowWrites {
			text += " On this server execute is read-only: operations that change the plant are refused."
		}
	}
	return text
}

func (s *mcpServer) handleToolsList(req *jsonRPCRequest) *jsonRPCResponse {
	var tools []mcpTool
	switch s.mode {
	case mcpModeCode:
		tools = codeModeTools(s.codeAllowWrites)
	case mcpModeAll:
		tools = append(codeModeTools(s.codeAllowWrites), classicTools()...)
	default:
		tools = classicTools()
	}
	return s.okResponse(req.ID, mcpToolsListResult{Tools: tools, TTLMs: listTTLMs, CacheScope: "private"})
}

var (
	classicToolsOnce sync.Once
	classicToolsList []mcpTool
	classicToolsByID map[string]mcpTool
)

// classicTools is the catalog of one tool per operation, annotated and with
// org_id added. It never changes while the process runs, so it is built once;
// code mode searches it and checks execute's calls against it.
func classicTools() []mcpTool {
	classicToolsOnce.Do(func() {
		classicToolsList = buildClassicTools()
		classicToolsByID = make(map[string]mcpTool, len(classicToolsList))
		for _, t := range classicToolsList {
			classicToolsByID[t.Name] = t
		}
	})
	return classicToolsList
}

func classicTool(name string) (mcpTool, bool) {
	classicTools()
	t, ok := classicToolsByID[name]
	return t, ok
}

func buildClassicTools() []mcpTool {
	tools := []mcpTool{
		{
			Name: "list_organizations",
			Description: "List the organizations this token can see. A global admin has no organization of its own: " +
				"pick one here and pass its id as org_id to the other tools.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "list_gateways",
			Description: "List all gateways, optionally filtered by organization",
			InputSchema: jsonSchema(map[string]interface{}{
				"org_id": propInt("Filter by organization ID (optional)"),
			}),
		},
		{
			Name: "list_tags",
			Description: "List tags: id, alias, gateway_id, data_type, eu_unit by default. " +
				"Narrow with gateway_id or area_id and search; fields=full for every field.",
			InputSchema: jsonSchema(map[string]interface{}{
				"gateway_id": propInt("Only this gateway's tags (optional)"),
				"area_id":    propInt("Only this area's tags (optional; ignored with gateway_id)"),
				"search":     propStr("Case-insensitive substring of the alias, or of the code when there is no alias (optional)"),
				"fields":     propStr("compact (default) or full"),
			}),
		},
		{
			Name: "get_tag_value",
			Description: "Last value of a tag, with its quality (good, uncertain, bad, or none when it never arrived), time, age and source: " +
				"live, or historic when it was read from the history because nothing arrives any more.",
			InputSchema: jsonSchema(map[string]interface{}{
				"tag_id": propInt("The tag ID"),
				"tag":    propStr("Its name or path, in place of tag_id"),
			}),
		},
		{
			Name:        "write_tag_value",
			Description: "Write a value to a tag",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tag_id": propInt("The tag ID"),
				"value":  propAny("The value to write (number, boolean, or string)"),
			}, []string{"tag_id", "value"}),
		},
		{
			Name: "get_tag_shadows",
			Description: "Last value of many tags at once, with gateway, quality (good, uncertain, bad, none), time, age and source (live or historic), " +
				"as get_tag_value answers for one.",
			InputSchema: jsonSchema(map[string]interface{}{
				"gateway_id": propInt("Only the tags of this gateway (optional)"),
			}),
		},
		{
			Name:        "list_active_alarms",
			Description: "List active alarms, optionally filtered by severity",
			InputSchema: jsonSchema(map[string]interface{}{
				"severity": propStr("Filter by severity: critical, warning, info (optional)"),
			}),
		},
		{
			Name:        "acknowledge_alarm",
			Description: "Acknowledge an alarm by ID (a comment is required where the organization or the alarm asks for one)",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"alarm_id": propInt("The alarm ID to acknowledge"),
				"comment":  propStr("Why / what was done (optional unless required)"),
			}, []string{"alarm_id"}),
		},
		{
			Name:        "get_fleet_status",
			Description: "Get the status of all edge deployments in the fleet",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "fleet_restart",
			Description: "Restart the edge software for an organization",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"org_id": propInt("The organization ID"),
			}, []string{"org_id"}),
		},
		{
			Name:        "list_lorawan_devices",
			Description: "List LoRaWAN devices for a gateway",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The gateway ID"),
			}, []string{"gateway_id"}),
		},
		{
			Name:        "import_lorawan_tags",
			Description: "Import LoRaWAN devices as tags for a gateway",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The gateway ID"),
				"devices":    propAny("Array of device objects to import"),
			}, []string{"gateway_id", "devices"}),
		},
		{
			Name:        "send_lorawan_downlink",
			Description: "Send a downlink message to a LoRaWAN device",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id":  propInt("The gateway ID"),
				"device_id":   propStr("The device ID"),
				"f_port":      propInt("LoRaWAN fPort (1-223)"),
				"payload_hex": propStr("Payload as hex string"),
				"confirmed":   propBool("Use confirmed downlink (optional, default false)"),
			}, []string{"gateway_id", "device_id", "f_port", "payload_hex"}),
		},
		{
			Name:        "get_aiops_summary",
			Description: "Get AI-powered operations summary",
			InputSchema: jsonSchema(map[string]interface{}{
				"hours": propInt("Number of hours to include (default 24)"),
			}),
		},
		{
			Name: "detect_anomalies",
			Description: "The hours of the last window_hours in which a tag was far from its usual values: the average, the lowest and the highest " +
				"value of each hour (of a counter, how much it went up) against the same of the baseline_days before, with the value, the usual one, " +
				"how many standard deviations apart they are, and high or low. Only status ok with no anomalies means that nothing happened: otherwise " +
				"note says why it cannot be told. Look at list_trend_notes and list_history_events before calling one a fault.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tag_id":        propInt("The tag ID to analyze"),
				"window_hours":  propInt("Hours to look at (default 168, seven days; up to 720)"),
				"baseline_days": propInt("Days before them the usual values are taken from (default 30; 7 to 365)"),
			}, []string{"tag_id"}),
		},
		{
			Name:        "get_alarm_digest",
			Description: "Alarms of the last hours: how many fired, are still active and cleared, by severity, and each one with its value and times",
			InputSchema: jsonSchema(map[string]interface{}{
				"hours": propInt("Number of hours to include (default 24)"),
			}),
		},
		{
			Name:        "check_health",
			Description: "Check the health and readiness of the OpenEdge API",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},

		// ── Forecasts ───────────────────────────────────────────────────────
		//
		// Where tags are going. A forecast is shown only when it beat
		// repeating the last value on the known history (status "ok");
		// "unreliable" ones exist but must not be presented as predictions.

		{
			Name: "get_forecast_overview",
			Description: "Every forecastable tag of the current organization with its forecast status " +
				"(ok, unreliable, learning, disabled, error, pending; ok with stable=true means the signal has " +
				"nothing more to predict than staying around its current value), signal kind, skill against a naive " +
				"forecast, the value expected at the end of the horizon with its P10–P90 band, the alarm " +
				"rules it may trip (risks: likelihood almost_certain / likely / possible, or trend = remaining " +
				"useful life, with when) and whether recent values fell outside the previous forecast (anomaly)",
			InputSchema: jsonSchema(map[string]interface{}{
				"status": propStr("Only this status (optional): ok, unreliable, learning, disabled, error, pending, or at_risk (an alarm rule likely or almost certain to trip)"),
				"site":   propStr("Only tags of this site, by name (optional)"),
			}),
		},
		{
			Name:        "get_tag_forecast",
			Description: "One tag's latest forecast: status, kind, engine and model, skill, coverage, and every step with P10/P50/P90",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tag_id": propInt("The tag ID"),
			}, []string{"tag_id"}),
		},
		{
			Name:        "refresh_tag_forecast",
			Description: "Forecast a tag now instead of waiting for its next scheduled run (admin), and return it",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tag_id": propInt("The tag ID"),
			}, []string{"tag_id"}),
		},
		{
			Name: "get_forecast_settings",
			Description: "Forecast settings of one level of the hierarchy: its own profile, what it inherits " +
				"from the levels above, and the effective result",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"scope":    propStr("org, site, area, gateway or tag"),
				"scope_id": propInt("The ID at that level (the organization's own ID for org)"),
			}, []string{"scope", "scope_id"}),
		},
		{
			Name: "set_forecast_settings",
			Description: "Change the forecast settings of one level (admin). Fields not given keep their value; " +
				"\"inherit\" (or horizon_hours 0) puts a field back to inheriting; clear removes the level's " +
				"profile. The levels below inherit unless they set their own.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"scope":         propStr("org, site, area, gateway or tag"),
				"scope_id":      propInt("The ID at that level"),
				"enabled":       propStr("on, off or inherit"),
				"kind":          propStr("auto, process, cyclic, degradation, counter, state, or inherit"),
				"horizon_hours": propInt("How far ahead, in hours (1–720; 0 = inherit)"),
				"context_days":  propInt("How much history to learn from, in days (1–365; 0 = inherit)"),
				"clear":         propBool("Remove the level's profile: inherit everything"),
			}, []string{"scope", "scope_id"}),
		},
		{
			Name: "get_forecast_setup",
			Description: "What forecasts already have to work with and what is missing, step by step: tags with " +
				"history, the Timestral model, machines, running tags, shifts, planned maintenance, OEE profiles, " +
				"levels with their own settings. Each step has state done / todo / wait / optional, a detail and " +
				"the tool that sets it up. Start here to set up forecasts for an organization",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "get_production_forecast",
			Description: "Production by the end of the shift, the day and the month: each OEE profile's OEE " +
				"expected at the end of the shift (or day) with availability, performance, quality, pieces and the " +
				"P10–P90 band, and every counter (energy, volume, pieces) or state (hours on) with its period " +
				"totals — so_far measured, q50 expected at the period's end, extrapolated when past the horizon",
			InputSchema: jsonSchema(map[string]interface{}{
				"site": propStr("Only counters of this site, by name (optional)"),
			}),
		},
		{
			Name: "get_oee_history",
			Description: "OEE history with availability, performance and quality, bucketed by hour, day or shift: " +
				"of one OEE profile, or of the whole plant when profile_id is omitted (the morning report). " +
				"Use for trends and the OEE chart",
			InputSchema: jsonSchema(map[string]interface{}{
				"profile_id": propInt("The OEE profile ID (list_oee_profiles); omit for the whole plant"),
				"from":       propStr(oeeFromHelp),
				"to":         propStr(oeeToHelp),
				"bucket":     propStr("hour, day or shift (optional: default hour)"),
			}),
		},
		{
			Name: "get_oee_by_shift",
			Description: "The OEE matrix by shift × day, of one OEE profile or of the whole plant when profile_id " +
				"is omitted: each shift of each day with availability, performance, quality and OEE. Use for the weekly shift table",
			InputSchema: jsonSchema(map[string]interface{}{
				"profile_id": propInt("The OEE profile ID (list_oee_profiles); omit for the whole plant"),
				"from":       propStr(oeeFromHelp),
				"to":         propStr(oeeToHelp),
			}),
		},
		{
			Name:        "get_loss_tree",
			Description: "The loss tree of one OEE profile: every downtime category with total minutes, occurrences and percent of total, sorted by duration (the Pareto of causes). Use to answer 'why is OEE low'",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"profile_id": propInt("The OEE profile ID (list_oee_profiles)"),
				"from":       propStr(oeeFromHelp),
				"to":         propStr(oeeToHelp),
			}, []string{"profile_id"}),
		},
		{
			Name:        "get_oee_reliability",
			Description: "MTBF and MTTR of one OEE profile over a period: uptime, number of breakdowns, mean time between failures and mean time to repair. Use for the maintenance diagnosis",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"profile_id": propInt("The OEE profile ID (list_oee_profiles)"),
				"from":       propStr(oeeFromHelp),
				"to":         propStr(oeeToHelp),
			}, []string{"profile_id"}),
		},
		{
			Name: "list_machines",
			Description: "Machines of the current organization: tags grouped by equipment, each with a health " +
				"score 0–100 (100 minus the worst problem among its tags: an alarm rule the forecast may trip, " +
				"or recent values outside the forecast), level good / watch / critical / unknown, and the issues",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "get_machine",
			Description: "One machine: health, issues, running-state tag, and every member tag with its forecast status",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"machine_id": propInt("The machine ID"),
			}, []string{"machine_id"}),
		},
		{
			Name: "save_machine",
			Description: "Create a machine (no machine_id: name and tag_ids required) or change one (admin). " +
				"Fields not given keep their value. A state tag (BOOL, true while running) makes the members' " +
				"forecasts learn from running time only",
			InputSchema: jsonSchema(map[string]interface{}{
				"machine_id":   propInt("The machine to change; omit to create one"),
				"name":         propStr("Name, unique in the organization"),
				"description":  propStr("Description"),
				"tag_ids":      propStr("Member tag IDs, comma separated (e.g. \"120,121,122\"); they replace the current ones"),
				"state_tag_id": propInt("BOOL tag that is true while the machine runs; 0 removes it"),
			}),
		},
		{
			Name:        "delete_machine",
			Description: "Delete a machine (admin). Its tags and their forecasts stay",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"machine_id": propInt("The machine ID"),
			}, []string{"machine_id"}),
		},
		{
			Name: "create_machines_from_gateways",
			Description: "Make one machine per gateway of the organization, with its historized numeric and BOOL " +
				"tags (admin). Machines that already have the name are left alone. A starting point: on a data " +
				"logger the gateway is the machine; split PLCs with several machines afterwards with save_machine",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},

		// ── Provisioning ────────────────────────────────────────────────────
		//
		// Everything below builds a plant rather than reading one. The read
		// tools above answer "what is happening"; these answer "make it exist",
		// which is the half an agent could not reach before.

		{
			Name:        "list_sites",
			Description: "List sites in the current organization",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "create_site",
			Description: "Create a site (the top level of the plant hierarchy: site -> area -> gateway -> tag)",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name":   propStr("Site name"),
				"org_id": propInt("Organization ID"),
			}, []string{"name", "org_id"}),
		},
		{
			Name:        "list_areas",
			Description: "List areas, optionally filtered by site",
			InputSchema: jsonSchema(map[string]interface{}{
				"site_id": propInt("Filter by site ID (optional)"),
			}),
		},
		{
			Name: "import_html_widget",
			Description: "Create a synoptic page showing one imported HTML widget full-canvas. " +
				"The page declares custom properties with <meta name=\"oe-props\" content=\"a, b, ts\"> " +
				"(or cwidget.on('...') calls); bind each to a tag id. The ts prop needs no tag: " +
				"the platform feeds the newest sample time automatically.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name":        propStr("Page name"),
				"html_source": propStr("Full HTML source of the widget page"),
				"bindings":    propAny("Array of {prop, tag_id, writable}; tag_id null leaves the prop unbound; writable lets the page command the tag (cwidget.write / assignment), each command confirmed by the operator"),
				"ts_prop":     propStr("Prop fed with the newest sample time (optional)"),
				"width":       propInt("Canvas width (optional, default 1280)"),
				"height":      propInt("Canvas height (optional, default 720)"),
			}, []string{"name", "html_source"}),
		},
		{
			Name:        "create_area",
			Description: "Create an area inside a site",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name":    propStr("Area name"),
				"site_id": propInt("Parent site ID"),
			}, []string{"name", "site_id"}),
		},
		{
			Name: "create_gateway",
			Description: "Create a gateway (a field device connection). driver_type selects the protocol: " +
				"MODBUS_TCP, S7, OPC_UA, MQTT, LORAWAN, BACNET_IP, KNX_IP, MBUS, SNMP, ETHERNET_IP, WMBUS, IEC_104 or DNP3. connection_config carries the " +
				"protocol's settings, e.g. {\"ip\":\"192.168.1.10\",\"port\":502} for Modbus TCP, " +
				"{\"ip\":\"192.168.1.20\",\"rack\":0,\"slot\":1} for S7, " +
				"{\"broker_host\":\"…\",\"broker_port\":1883,\"broker_username\":\"…\",\"broker_password\":\"…\"," +
				"\"decoder_preset\":\"mido\",\"stale_after_minutes\":420} for MQTT from an external broker " +
				"with a payload decoder, {\"cov_enabled\":true} for a BACnet/IP building network found by broadcast " +
				"(add bbmd_address or discovery_targets for other subnets; then scan_bacnet_network), " +
				"{\"gateway_ip\":\"192.168.1.10\"} for a KNX bus through a KNX/IP interface (or {\"mode\":\"routing\"} " +
				"for a KNX/IP router; then import_knx_group_addresses with the ETS export), " +
				"{\"host\":\"192.168.1.30\",\"port\":10001} for M-Bus meters behind a serial-over-TCP converter " +
				"(then scan_mbus_network), {\"host\":\"192.168.1.40\",\"version\":\"2c\",\"community\":\"public\"} for an SNMP agent " +
				"(UPS, PDU, switch; version 3 with username, auth_protocol, auth_passphrase, priv_protocol, priv_passphrase; " +
				"trap_port 1162 to receive traps; then scan_snmp_agent), {\"host\":\"192.168.1.50\",\"path\":\"1,0\"} for an " +
				"EtherNet/IP controller (Logix in slot 0; then upload_enip_tags), {\"device\":\"/dev/ttyUSB0\",\"mode\":\"T1\"} " +
				"for wireless M-Bus meters through an iM871A stick (then list_wmbus_meters). Writes on SNMP and EtherNet/IP " +
				"need writes_enabled true.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name":              propStr("Gateway name"),
				"area_id":           propInt("Parent area ID"),
				"driver_type":       propStr("MODBUS_TCP, S7, OPC_UA, MQTT, LORAWAN, BACNET_IP, KNX_IP, MBUS, SNMP, ETHERNET_IP, WMBUS, IEC_104 or DNP3"),
				"connection_config": propAny("Protocol settings as an object. OPC UA: endpoint, security_mode (None|Sign|SignAndEncrypt|Auto), security_policy (e.g. Basic256Sha256, or Auto), auth_mode (Anonymous|Username|Certificate), username, password"),
				"scan_rate_ms":      propInt("Poll interval in milliseconds (default 1000)"),
			}, []string{"name", "area_id", "driver_type", "connection_config"}),
		},
		{
			Name:        "create_tag",
			Description: "Create a single tag on a gateway.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("Gateway ID"),
				"code":       propStr("Device address, e.g. 40001 for Modbus, DB10.DBX0.0 for S7, 1001/AI:3 for BACnet"),
				"alias":      propStr("Human-readable name"),
				"data_type":  propStr("INT, REAL, BOOL, DINT or STRING"),
				"historize":  propBool("Store its values in the history (default false)"),
				"historize_mode": propStr("What is stored: change (default: when the value moves by the deadband or more, and once every ten minutes), " +
					"all (rare data: analyses, daily reads), interval"),
				"historize_deadband":        propNum("Smallest change that is stored, in the tag's unit, for mode change (default 0: any)"),
				"historize_min_interval_ms": propInt("Store no more often than this; the interval of mode interval"),
				"scaling_enabled":           propBool("Convert raw to engineering units"),
				"scaling_raw_min":           propAny("Raw range minimum, e.g. 0"),
				"scaling_raw_max":           propAny("Raw range maximum, e.g. 27648"),
				"scaling_eu_min":            propAny("Engineering range minimum, e.g. 0"),
				"scaling_eu_max":            propAny("Engineering range maximum, e.g. 100"),
				"eu_unit":                   propStr("Engineering unit, e.g. bar"),
			}, []string{"gateway_id", "code", "alias", "data_type"}),
		},
		{
			Name:        "delete_tag",
			Description: "Delete a tag. This also deletes everything the historian recorded for it.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tag_id": propInt("Tag ID"),
			}, []string{"tag_id"}),
		},
		{
			Name: "set_tag_alarms",
			Description: "Replace a tag's alarm definitions. Send the whole set: this endpoint " +
				"replaces rather than appends.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"tag_id": propInt("Tag ID"),
				"alarms": propAny("Array of {alarm_type: high|low, threshold, severity, message, " +
					"deadband, delay_seconds, enabled}"),
			}, []string{"tag_id", "alarms"}),
		},

		// ── Synoptics (SCADA mimic pages) ───────────────────────────────────

		{
			Name:        "list_synoptics",
			Description: "List SCADA mimic pages in the current organization",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "get_synoptic",
			Description: "Get one mimic page including its full widget layout",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"synoptic_id": propInt("Synoptic ID"),
			}, []string{"synoptic_id"}),
		},
		{
			Name: "create_synoptic",
			Description: "Create a SCADA mimic page. layout is an array of widgets, each with " +
				"{id, type, x, y, w, h, tagId, config}. Widget types: label, value, gauge, bargraph, " +
				"indicator, button, setpoint, tank, silo, pump, valve, motor, fan, compressor, heater, " +
				"mixer, conveyor, pipe, image, clock, html; for buildings damper, filter, coil " +
				"(config.coilType heating|cooling), recovery, humidifier, chiller, boiler and duct " +
				"(config.ductType supply|extract, config.tagFlow). damper and coil take a position: " +
				"config.tagPosition, or a numeric main tag in %. A value widget shows a tag's state " +
				"text (value_labels) instead of the number; a setpoint on a BACnet tag offers Release.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"name":             propStr("Page name"),
				"description":      propStr("What this page shows"),
				"background_color": propStr("Canvas background, e.g. #D9DEDD"),
				"canvas_w":         propInt("Canvas width in pixels (default 1280)"),
				"canvas_h":         propInt("Canvas height in pixels (default 720)"),
				"layout":           propAny("Array of widget objects"),
			}, []string{"name"}),
		},
		{
			Name: "update_synoptic",
			Description: "Replace a mimic page's layout. Send the whole layout — it is saved " +
				"atomically. Pass expected_updated_at from get_synoptic and the save is refused " +
				"if somebody else changed the page meanwhile, rather than overwriting their work.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"synoptic_id":         propInt("Synoptic ID"),
				"name":                propStr("Page name"),
				"description":         propStr("What this page shows"),
				"background_color":    propStr("Canvas background"),
				"canvas_w":            propInt("Canvas width"),
				"canvas_h":            propInt("Canvas height"),
				"layout":              propAny("The complete widget array"),
				"expected_updated_at": propStr("updated_at from get_synoptic, to detect a concurrent edit"),
			}, []string{"synoptic_id", "name", "layout"}),
		},
		{
			Name: "get_opcua_certificate",
			Description: "The client certificate an OPC UA gateway presents to its server (thumbprint, application URI, PEM). " +
				"With security Sign/SignAndEncrypt or certificate login the server must trust it: give it to the server's administrator.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"gateway_id": propInt("The OPC UA gateway ID"),
			}, []string{"gateway_id"}),
		},
		{
			Name:        "delete_synoptic",
			Description: "Delete a SCADA mimic page",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"synoptic_id": propInt("Synoptic ID"),
			}, []string{"synoptic_id"}),
		},
	}

	tools = append(tools, resourceTools()...)
	tools = append(tools, bacnetTools()...)
	tools = append(tools, knxTools()...)
	tools = append(tools, mbusTools()...)
	tools = append(tools, snmpTools()...)
	tools = append(tools, enipTools()...)
	tools = append(tools, wmbusTools()...)
	tools = append(tools, utilityTools()...)
	tools = append(tools, equipmentTools()...)
	tools = append(tools, unsTools()...)
	tools = append(tools, historyTools()...)
	tools = append(tools, oeeWriteTools()...)
	tools = append(tools, moduleTools()...)
	tools = append(tools, calcTools()...)
	tools = append(tools, reportTools()...)
	tools = append(tools, alarmWorkflowTools()...)
	tools = append(tools, energyTools()...)
	tools = append(tools, mesTools()...)
	tools = append(tools, schedulingTools()...)
	tools = append(tools, customFieldTools()...)
	tools = append(tools, buildingsTools()...)
	tools = append(tools, automationTools()...)
	tools = append(tools, tenantsOccupancySpecialTools()...)
	tools = append(tools, complianceTools()...)
	tools = append(tools, qualityLaborTools()...)
	tools = append(tools, forecastQuestionTools()...)
	tools = append(tools, batchTools()...)
	tools = append(tools, assessmentTools()...)
	tools = append(tools, nis2Tools()...)
	tools = append(tools, nis2RegisterTools()...)
	tools = append(tools, otAssetTools()...)
	tools = append(tools, otIDSRiskTools()...)
	tools = append(tools, sequenceTools()...)
	tools = append(tools, engineeringTools()...)
	tools = append(tools, shiftLogTools()...)
	tools = append(tools, protocolServerTools()...)
	tools = append(tools, serverStateTools()...)
	tools = append(tools, apiKeyTools()...)
	for i := range tools {
		tools[i].Annotations = annotateTool(tools[i].Name)
		addOrgArg(&tools[i])
	}
	return tools
}

// ---- Prompts --------------------------------------------------------------

// mcpPrompt describes one guided workflow: the text tells the agent which
// tools to call in which order. Arguments are filled in from prompts/get.
type mcpPrompt struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Arguments   []mcpPromptArg `json:"arguments,omitempty"`
}

type mcpPromptArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

func openedgePrompts() []mcpPrompt {
	return []mcpPrompt{
		{
			Name:        "daily-digest",
			Description: "Riepilogo 24h di un'organizzazione: salute, allarmi attivi, digest",
			Arguments: []mcpPromptArg{
				{Name: "org_id", Description: "Organization ID", Required: true},
			},
		},
		{
			Name:        "offline-triage",
			Description: "Trova le centraline mute e capisci da quando non mandano dati",
			Arguments: []mcpPromptArg{
				{Name: "org_id", Description: "Organization ID", Required: true},
			},
		},
		{
			Name:        "forecast-review",
			Description: "Cosa è in arrivo e dove stanno andando i tag: soglie a rischio, manutenzioni, ricambi, ordini, tag da sistemare",
			Arguments: []mcpPromptArg{
				{Name: "org_id", Description: "Organization ID", Required: true},
			},
		},
		{
			Name:        "forecast-setup",
			Description: "Configura le previsioni passo per passo: macchine, tag di marcia, turni, manutenzioni, profili OEE, orizzonte",
			Arguments: []mcpPromptArg{
				{Name: "org_id", Description: "Organization ID", Required: true},
			},
		},
		{
			Name:        "commission-gateway",
			Description: "Checklist di messa in servizio: gateway, tag, allarmi, verifica",
			Arguments: []mcpPromptArg{
				{Name: "gateway_id", Description: "Gateway ID just created", Required: true},
			},
		},
	}
}

func (s *mcpServer) handlePromptsList(req *jsonRPCRequest) *jsonRPCResponse {
	return s.okResponse(req.ID, map[string]interface{}{
		"prompts": openedgePrompts(), "ttlMs": listTTLMs, "cacheScope": "private",
	})
}

func (s *mcpServer) handlePromptsGet(req *jsonRPCRequest) *jsonRPCResponse {
	var params struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return s.errResponse(req.ID, -32602, "invalid params: "+err.Error())
	}
	arg := func(k string) string {
		if params.Arguments == nil {
			return ""
		}
		v, _ := params.Arguments[k].(string)
		if v == "" {
			if f, ok := params.Arguments[k].(float64); ok {
				return strconv.Itoa(int(f))
			}
		}
		return v
	}
	var text string
	switch params.Name {
	case "daily-digest":
		org := arg("org_id")
		text = "Scrivi il riepilogo delle ultime 24h per l'organization " + org + ": " +
			"1) check_health, 2) list_active_alarms, 3) get_alarm_digest. " +
			"Rispondi in italiano, prima la salute, poi i critici, poi il resto. " +
			"Un valore stale non va mai presentato come buono."
	case "offline-triage":
		org := arg("org_id")
		text = "Trova le centraline mute dell'organization " + org + ": " +
			"1) get_fleet_status per lo stato, 2) per ogni gateway offline get_tag_shadows " +
			"e get_history_range per datare l'ultimo dato reale, list_history_events per le interruzioni. " +
			"Distingui 'mai contattato' da 'muto da una data': il secondo va in campo."
	case "forecast-review":
		org := arg("org_id")
		text = "Rivedi le previsioni dell'organization " + org + ": " +
			"1) get_upcoming_predictions: cosa è in arrivo (soglie, manutenzioni, ricambi, ordini, energia), prima " +
			"quello con attention=true, 2) get_forecast_overview, 3) per i tag 'ok' confronta il valore previsto a fine " +
			"orizzonte (e la fascia P10–P90) con le soglie di list_active_alarms e get_tag_value, 4) get_tag_forecast " +
			"sui tag a rischio. Rispondi in italiano: prima cosa richiede un'azione e quando, poi i tag in " +
			"degrado. Di' sempre quanto fidarsi (trust). Una previsione 'unreliable' o 'learning' NON è una " +
			"previsione: dilla come tale, mai come dato."
	case "forecast-setup":
		org := arg("org_id")
		text = "Configura le previsioni dell'organization " + org + ". 1) get_forecast_setup: elenca i passi " +
			"(fatto / da fare / in corso / facoltativo). 2) Per ogni passo da fare proponi cosa fare con i dati " +
			"reali (list_gateways, list_tags, list_machines, list_shifts, list_oee_profiles) e CHIEDI conferma prima " +
			"di ogni scrittura: create_machines_from_gateways, save_machine con state_tag_id (un tag BOOL vero in " +
			"marcia), save_shifts, save_maintenance, save_oee_profiles (contatore pezzi, obiettivo pezzi/ora), " +
			"set_forecast_settings per orizzonte e storico di un sito o gateway. 3) Alla fine di nuovo " +
			"get_forecast_setup e riepiloga in italiano. Non inventare tag o orari: se mancano, chiedili."
	case "commission-gateway":
		gw := arg("gateway_id")
		text = "Metti in servizio il gateway " + gw + " in ordine: " +
			"1) list_tags per verificare i tag, 2) get_tag_value su ognuno per il primo " +
			"dato reale, 3) set_tag_alarms con le soglie del cliente, " +
			"4) check_health finale. Fermati e riporta se un tag non ha mai mandato dati."
	default:
		return s.errResponse(req.ID, -32602, "unknown prompt: "+params.Name)
	}
	return s.okResponse(req.ID, map[string]interface{}{
		"messages": []map[string]interface{}{
			{"role": "user", "content": map[string]interface{}{"type": "text", "text": text}},
		},
	})
}

func (s *mcpServer) handleToolsCall(req *jsonRPCRequest) *jsonRPCResponse {
	var params mcpCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return s.errResponse(req.ID, -32602, "invalid params: "+err.Error())
	}

	log.Printf("tool call: %s args=%v", params.Name, params.Arguments)

	var (
		result string
		err    error
	)
	switch {
	case s.offersCodeMode() && params.Name == codeToolSearch:
		result, err = s.codeSearch(params.Arguments)
	case s.offersCodeMode() && params.Name == codeToolExecute:
		result, err = s.codeExecute(params.Arguments)
	case s.mode == mcpModeCode:
		// Code mode lists two tools; the others are reached through execute.
		err = fmt.Errorf("unknown tool: %s (in code mode, use search and execute)", params.Name)
	default:
		if params.Arguments == nil {
			params.Arguments = map[string]interface{}{}
		}
		result, err = s.executeTool(params.Name, params.Arguments)
	}
	if err != nil {
		if api.Unauthorized(err) {
			s.upstreamUnauthorized = true
		}
		log.Printf("tool error: %s: %v", params.Name, err)
		return s.okResponse(req.ID, mcpCallResult{
			Content: []mcpContent{{Type: "text", Text: fmt.Sprintf("Error: %v", err)}},
			IsError: true,
		})
	}

	return s.okResponse(req.ID, mcpCallResult{
		Content: []mcpContent{{Type: "text", Text: capOutput(compactJSON(result))}},
	})
}

// mcpMaxOutputBytes caps one tool result: about 25k tokens. Past it a client
// either cuts the text itself or fills the model's context with it.
var mcpMaxOutputBytes = 100_000

// compactJSON drops the indentation the API helpers add for humans: a third of
// the bytes of a typical answer, and nothing a model needs.
func compactJSON(s string) string {
	t := strings.TrimSpace(s)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return s
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(t)); err != nil {
		return s
	}
	return buf.String()
}

// orgArgHelp describes the org_id every organization-scoped tool takes.
// The full explanation is in the server instructions, said once: repeated in
// all 300 tools it was a third of the whole tools/list.
const orgArgHelp = "Organization ID (optional; default: the server's organization)"

// Tools that are not about one organization.
var orgFreeTools = map[string]bool{"list_organizations": true, "check_health": true, "get_fleet_status": true, "list_module_catalog": true,
	"get_server_state": true, "run_backup": true}

// addOrgArg gives an organization-scoped tool its optional org_id.
func addOrgArg(t *mcpTool) {
	if orgFreeTools[t.Name] {
		return
	}
	schema, ok := t.InputSchema.(map[string]interface{})
	if !ok {
		return
	}
	props, ok := schema["properties"].(map[string]interface{})
	if !ok {
		return
	}
	if _, has := props["org_id"]; !has {
		// No description: what org_id means is said once, in the server
		// instructions. Repeated on 300 tools it was a quarter of tools/list.
		props["org_id"] = map[string]interface{}{"type": "integer"}
	}
}

// executeTool runs a tool, for the organization named by org_id when the
// call gives one. Which organization the token may see is the core API's
// decision, not this one's.
func (s *mcpServer) executeTool(name string, args map[string]interface{}) (string, error) {
	// An agent never signs: whatever a call carries as "signature" is
	// dropped here, and the core API refuses signatures from this client
	// anyway (X-OpenEdge-Client: mcp).
	delete(args, "signature")
	if org := intArg(args, "org_id"); org > 0 && !orgFreeTools[name] && org != s.client.OrgID() {
		scoped := *s
		scoped.client = s.client.WithOrg(org)
		return scoped.runTool(name, args)
	}
	return s.runTool(name, args)
}

func (s *mcpServer) runTool(name string, args map[string]interface{}) (string, error) {
	if out, ok, err := s.callResourceTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.bacnetTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.knxTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.mbusTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.snmpTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.enipTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.wmbusTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.utilityTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.equipmentTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.unsTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.oeeWriteTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.historyTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.moduleTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.calcTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.reportTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.alarmWorkflowTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.energyTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.mesTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.schedulingTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.customFieldTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.buildingsTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.automationTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.tenantsOccupancySpecialTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.complianceTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.qualityLaborTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.forecastQuestionTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.batchTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.assessmentTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.nis2Tool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.nis2RegisterTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.otAssetTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.otIDSRiskTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.engineeringTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.sequenceTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.shiftLogTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.protocolServerTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.serverStateTool(name, args); ok {
		return out, err
	}
	if out, ok, err := s.apiKeyTool(name, args); ok {
		return out, err
	}
	switch name {
	case "list_organizations":
		return s.toolGet("/api/organizations")

	case "list_gateways":
		path := "/api/gateways"
		if orgID := intArg(args, "org_id"); orgID > 0 {
			path += "?org_id=" + strconv.Itoa(orgID)
		}
		return s.toolGet(path)

	case "list_tags":
		data, err := s.client.RawGet(listTagsPath(args))
		if err != nil {
			return "", err
		}
		return shapeTags(data, args)

	case "get_tag_value":
		return s.toolTagValue(args)

	case "write_tag_value":
		tagID := intArg(args, "tag_id")
		if tagID == 0 {
			return "", fmt.Errorf("tag_id is required")
		}
		value, ok := args["value"]
		if !ok {
			return "", fmt.Errorf("value is required")
		}
		// The plant write endpoint: the write-tags permission, the audit log,
		// and the same rules for an OAuth token as for a login. The i3X
		// endpoint wants the i3x_write flag instead, which OAuth tokens never
		// carry, so an operator allowed to write could not from the agent.
		body := map[string]interface{}{"value": value}
		return s.toolPost(fmt.Sprintf("/api/tags/%d/write", tagID), body)

	case "get_opcua_certificate":
		gwID := intArg(args, "gateway_id")
		if gwID <= 0 {
			return "", fmt.Errorf("gateway_id is required")
		}
		return s.toolGet(fmt.Sprintf("/api/gateways/%d/opcua-certificate", gwID))

	case "get_tag_shadows":
		return s.toolTagValues(intArg(args, "gateway_id"))

	case "list_active_alarms":
		path := "/api/alarms/active"
		if sev := strArg(args, "severity"); sev != "" {
			path += "?severity=" + sev
		}
		return s.toolGet(path)

	case "acknowledge_alarm":
		alarmID := intArg(args, "alarm_id")
		if alarmID == 0 {
			return "", fmt.Errorf("alarm_id is required")
		}
		var body interface{}
		if c := strArg(args, "comment"); c != "" {
			body = map[string]interface{}{"comment": c}
		}
		return s.toolPost(fmt.Sprintf("/api/alarms/%d/ack", alarmID), body)

	case "get_fleet_status":
		return s.toolGet("/api/fleet/status")

	case "fleet_restart":
		orgID := intArg(args, "org_id")
		if orgID == 0 {
			return "", fmt.Errorf("org_id is required")
		}
		return s.toolPost(fmt.Sprintf("/api/organizations/%d/edge-restart", orgID), nil)

	case "list_lorawan_devices":
		gwID := intArg(args, "gateway_id")
		if gwID == 0 {
			return "", fmt.Errorf("gateway_id is required")
		}
		return s.toolGet(fmt.Sprintf("/api/gateways/%d/lorawan/devices", gwID))

	case "import_lorawan_tags":
		gwID := intArg(args, "gateway_id")
		if gwID == 0 {
			return "", fmt.Errorf("gateway_id is required")
		}
		devices, ok := args["devices"]
		if !ok {
			return "", fmt.Errorf("devices is required")
		}
		return s.toolPost(fmt.Sprintf("/api/gateways/%d/lorawan/devices/import", gwID), devices)

	case "send_lorawan_downlink":
		gwID := intArg(args, "gateway_id")
		if gwID == 0 {
			return "", fmt.Errorf("gateway_id is required")
		}
		deviceID := strArg(args, "device_id")
		if deviceID == "" {
			return "", fmt.Errorf("device_id is required")
		}
		fPort := intArg(args, "f_port")
		if fPort == 0 {
			return "", fmt.Errorf("f_port is required")
		}
		payloadHex := strArg(args, "payload_hex")
		if payloadHex == "" {
			return "", fmt.Errorf("payload_hex is required")
		}
		body := map[string]interface{}{
			"device_id":   deviceID,
			"f_port":      fPort,
			"payload_hex": payloadHex,
			"confirmed":   boolArg(args, "confirmed"),
		}
		return s.toolPost(fmt.Sprintf("/api/gateways/%d/lorawan/downlink", gwID), body)

	case "get_aiops_summary":
		hours := intArg(args, "hours")
		if hours == 0 {
			hours = 24
		}
		return s.toolGet(fmt.Sprintf("/api/aiops/summary?hours=%d", hours))

	case "detect_anomalies":
		tagID := intArg(args, "tag_id")
		if tagID == 0 {
			return "", fmt.Errorf("tag_id is required")
		}
		return s.toolGet(anomaliesPath(tagID, intArg(args, "window_hours"), intArg(args, "baseline_days")))

	case "get_alarm_digest":
		hours := intArg(args, "hours")
		if hours == 0 {
			hours = 24
		}
		return s.toolGet(fmt.Sprintf("/api/aiops/alarms/digest?hours=%d", hours))

	case "get_forecast_overview":
		raw, err := s.client.RawGet("/api/forecast/overview")
		if err != nil {
			return "", err
		}
		var ov forecastOverview
		if err := json.Unmarshal(raw, &ov); err != nil {
			return prettyJSON(raw), nil
		}
		ov.Tags = filterForecastOverview(ov.Tags, strArg(args, "status"), strArg(args, "site"))
		data, _ := json.MarshalIndent(ov, "", "  ")
		return string(data), nil

	case "get_tag_forecast", "refresh_tag_forecast":
		tagID := intArg(args, "tag_id")
		if tagID == 0 {
			return "", fmt.Errorf("tag_id is required")
		}
		if name == "refresh_tag_forecast" {
			return s.toolPost(fmt.Sprintf("/api/tags/%d/forecast/refresh", tagID), nil)
		}
		return s.toolGet(fmt.Sprintf("/api/tags/%d/forecast", tagID))

	case "get_forecast_settings", "set_forecast_settings":
		scope, id := strArg(args, "scope"), intArg(args, "scope_id")
		if scope == "" || id == 0 {
			return "", fmt.Errorf("scope and scope_id are required")
		}
		if name == "get_forecast_settings" {
			return s.toolGet(forecastProfilePath(scope, id))
		}
		changes := map[string]interface{}{}
		for _, k := range []string{"enabled", "kind", "horizon_hours", "context_days"} {
			if v, ok := args[k]; ok {
				changes[k] = v
			}
		}
		raw, err := setForecastSettings(s.client.RawGet, func(path string, body interface{}) ([]byte, error) {
			out, err := s.toolPut(path, body)
			return []byte(out), err
		}, scope, id, changes, boolArg(args, "clear"))
		if err != nil {
			return "", err
		}
		return string(raw), nil

	case "get_forecast_setup":
		steps, err := forecastSetup(s.client.RawGet)
		if err != nil {
			return "", err
		}
		out, _ := json.MarshalIndent(steps, "", "  ")
		return string(out), nil

	case "get_production_forecast":
		data, err := productionForecast(s.client.RawGet, strArg(args, "site"))
		if err != nil {
			return "", err
		}
		out, _ := json.MarshalIndent(data, "", "  ")
		return string(out), nil

	case "get_oee_history", "get_oee_by_shift", "get_loss_tree", "get_oee_reliability":
		path, query, err := oeeToolRequest(name, args)
		if err != nil {
			return "", err
		}
		return s.toolGet(path + "?" + query.Encode())

	case "list_machines":
		return s.toolGet("/api/forecast/assets")

	case "get_machine", "delete_machine":
		id := intArg(args, "machine_id")
		if id == 0 {
			return "", fmt.Errorf("machine_id is required")
		}
		if name == "delete_machine" {
			if _, err := s.toolDelete(fmt.Sprintf("/api/forecast/assets/%d", id)); err != nil {
				return "", err
			}
			return fmt.Sprintf("machine %d deleted", id), nil
		}
		return s.toolGet(fmt.Sprintf("/api/forecast/assets/%d", id))

	case "save_machine":
		ch, err := machineChangesFromArgs(args)
		if err != nil {
			return "", err
		}
		raw, err := saveMachine(s.client.RawGet, s.client.RawPost, func(path string, body interface{}) ([]byte, error) {
			out, perr := s.toolPut(path, body)
			return []byte(out), perr
		}, intArg(args, "machine_id"), ch)
		if err != nil {
			return "", err
		}
		return prettyJSON(raw), nil

	case "create_machines_from_gateways":
		return s.toolPost("/api/forecast/assets/from-gateways", map[string]interface{}{})

	case "check_health":
		var liveResult interface{}
		var readyResult interface{}
		liveErr := s.client.Get("/health", &liveResult)
		readyErr := s.client.Get("/ready", &readyResult)

		combined := map[string]interface{}{
			"health": liveResult,
			"ready":  readyResult,
		}
		if liveErr != nil {
			combined["health_error"] = liveErr.Error()
		}
		if readyErr != nil {
			combined["ready_error"] = readyErr.Error()
		}
		data, _ := json.MarshalIndent(combined, "", "  ")
		return string(data), nil

	// ── Provisioning ────────────────────────────────────────────────────────

	case "list_sites":
		return s.toolGet("/api/sites")

	case "create_site":
		name := strArg(args, "name")
		orgID := intArg(args, "org_id")
		if name == "" || orgID == 0 {
			return "", fmt.Errorf("name and org_id are required")
		}
		return s.toolPost("/api/sites", map[string]interface{}{"name": name, "org_id": orgID})

	case "list_areas":
		path := "/api/areas"
		if siteID := intArg(args, "site_id"); siteID > 0 {
			path += "?site_id=" + strconv.Itoa(siteID)
		}
		return s.toolGet(path)

	case "create_area":
		name := strArg(args, "name")
		siteID := intArg(args, "site_id")
		if name == "" || siteID == 0 {
			return "", fmt.Errorf("name and site_id are required")
		}
		return s.toolPost("/api/areas", map[string]interface{}{"name": name, "site_id": siteID})

	case "import_html_widget":
		name := strArg(args, "name")
		source := strArg(args, "html_source")
		if name == "" || source == "" {
			return "", fmt.Errorf("name and html_source are required")
		}
		width := intArg(args, "width")
		if width <= 0 {
			width = 1280
		}
		height := intArg(args, "height")
		if height <= 0 {
			height = 720
		}
		bindings, err := htmlBindings(args["bindings"])
		if err != nil {
			return "", err
		}
		return s.toolPost("/api/synoptics", map[string]interface{}{
			"name":             name,
			"background_color": "#D9DEDD",
			"canvas_w":         width,
			"canvas_h":         height,
			"layout": []map[string]interface{}{
				{
					"id":   "html-widget",
					"type": "html",
					"x":    0, "y": 0,
					"w": width, "h": height,
					"label": name,
					"config": map[string]interface{}{
						"htmlSource": source,
						"bindings":   bindings,
						"tsProp":     strArg(args, "ts_prop"),
					},
				},
			},
		})

	case "create_gateway":
		name := strArg(args, "name")
		areaID := intArg(args, "area_id")
		driver := strArg(args, "driver_type")
		if name == "" || areaID == 0 || driver == "" {
			return "", fmt.Errorf("name, area_id and driver_type are required")
		}
		conn, ok := args["connection_config"]
		if !ok {
			return "", fmt.Errorf("connection_config is required — for MODBUS_TCP it is " +
				`{"ip":"...","port":502}`)
		}
		body := map[string]interface{}{
			"name": name, "area_id": areaID,
			"driver_type": driver, "connection_config": conn,
		}
		if rate := intArg(args, "scan_rate_ms"); rate > 0 {
			body["scan_rate_ms"] = rate
		} else {
			body["scan_rate_ms"] = 1000
		}
		return s.toolPost("/api/gateways", body)

	case "create_tag":
		gwID := intArg(args, "gateway_id")
		if gwID == 0 {
			return "", fmt.Errorf("gateway_id is required")
		}
		body := map[string]interface{}{
			"gateway_id": gwID,
			"code":       strArg(args, "code"),
			"alias":      strArg(args, "alias"),
			"data_type":  strArg(args, "data_type"),
		}
		// Only forward the optional fields that were actually supplied, so an
		// omitted flag keeps the server's default instead of being set false.
		for _, k := range []string{"historize", "historize_mode", "historize_deadband", "historize_min_interval_ms", "scaling_enabled", "scaling_raw_min",
			"scaling_raw_max", "scaling_eu_min", "scaling_eu_max", "eu_unit"} {
			if v, ok := args[k]; ok {
				body[k] = v
			}
		}
		return s.toolPost("/api/tags", body)

	case "delete_tag":
		tagID := intArg(args, "tag_id")
		if tagID == 0 {
			return "", fmt.Errorf("tag_id is required")
		}
		return s.toolDelete(fmt.Sprintf("/api/tags/%d", tagID))

	case "set_tag_alarms":
		tagID := intArg(args, "tag_id")
		alarms, ok := args["alarms"]
		if tagID == 0 || !ok {
			return "", fmt.Errorf("tag_id and alarms are required")
		}
		return s.toolPut(fmt.Sprintf("/api/tags/%d/alarms", tagID), alarms)

	// ── Synoptics ───────────────────────────────────────────────────────────

	case "list_synoptics":
		return s.toolGet("/api/synoptics")

	case "get_synoptic":
		id := intArg(args, "synoptic_id")
		if id == 0 {
			return "", fmt.Errorf("synoptic_id is required")
		}
		return s.toolGet(fmt.Sprintf("/api/synoptics/%d", id))

	case "create_synoptic":
		name := strArg(args, "name")
		if name == "" {
			return "", fmt.Errorf("name is required")
		}
		return s.toolPost("/api/synoptics", synopticBody(args, name))

	case "update_synoptic":
		id := intArg(args, "synoptic_id")
		name := strArg(args, "name")
		if id == 0 || name == "" {
			return "", fmt.Errorf("synoptic_id and name are required")
		}
		body := synopticBody(args, name)
		if ts := strArg(args, "expected_updated_at"); ts != "" {
			body["expected_updated_at"] = ts
		}
		return s.toolPut(fmt.Sprintf("/api/synoptics/%d", id), body)

	case "delete_synoptic":
		id := intArg(args, "synoptic_id")
		if id == 0 {
			return "", fmt.Errorf("synoptic_id is required")
		}
		return s.toolDelete(fmt.Sprintf("/api/synoptics/%d", id))

	default:
		return "", fmt.Errorf("unknown tool: %s", name)
	}
}

// synopticBody assembles a mimic-page payload, filling the canvas defaults the
// API expects when the caller only cares about the widgets.
func synopticBody(args map[string]interface{}, name string) map[string]interface{} {
	body := map[string]interface{}{
		"name":             name,
		"description":      strArg(args, "description"),
		"background_color": "#D9DEDD",
		"canvas_w":         1280,
		"canvas_h":         720,
		"layout":           []interface{}{},
	}
	if v := strArg(args, "background_color"); v != "" {
		body["background_color"] = v
	}
	if v := intArg(args, "canvas_w"); v > 0 {
		body["canvas_w"] = v
	}
	if v := intArg(args, "canvas_h"); v > 0 {
		body["canvas_h"] = v
	}
	if v, ok := args["layout"]; ok {
		body["layout"] = v
	}
	return body
}

// toolGet calls GET on path and returns pretty JSON.
func (s *mcpServer) toolGet(path string) (string, error) {
	data, err := s.client.RawGet(path)
	if err != nil {
		return "", err
	}
	return prettyJSON(data), nil
}

// toolPost calls POST on path with body and returns pretty JSON.
func (s *mcpServer) toolPost(path string, body interface{}) (string, error) {
	data, err := s.client.RawPost(path, body)
	if err != nil {
		return "", err
	}
	return prettyJSON(data), nil
}

// toolPut calls PUT on path with body and returns pretty JSON.
func (s *mcpServer) toolPut(path string, body interface{}) (string, error) {
	var result interface{}
	if err := s.client.Put(path, body, &result); err != nil {
		return "", err
	}
	data, _ := json.MarshalIndent(result, "", "  ")
	return string(data), nil
}

// prettyJSON tries to pretty-print raw JSON; returns as-is on error.
func prettyJSON(data []byte) string {
	var v interface{}
	if err := json.Unmarshal(data, &v); err != nil {
		return string(data)
	}
	pretty, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return string(data)
	}
	return string(pretty)
}

// ---- argument helpers ---------------------------------------------------------

func intArg(args map[string]interface{}, key string) int {
	v, ok := args[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}

func strArg(args map[string]interface{}, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func boolArg(args map[string]interface{}, key string) bool {
	v, ok := args[key]
	if !ok {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	if s, ok := v.(string); ok {
		return strings.ToLower(s) == "true"
	}
	return false
}

// ---- JSON Schema helpers ------------------------------------------------------

func jsonSchema(props map[string]interface{}) interface{} {
	return map[string]interface{}{
		"type":       "object",
		"properties": props,
	}
}

func jsonSchemaRequired(props map[string]interface{}, required []string) interface{} {
	if len(required) == 0 {
		return jsonSchema(props) // "required": null is not valid JSON Schema
	}
	return map[string]interface{}{
		"type":       "object",
		"properties": props,
		"required":   required,
	}
}

func propInt(desc string) interface{} {
	return map[string]interface{}{"type": "integer", "description": desc}
}

func propStr(desc string) interface{} {
	return map[string]interface{}{"type": "string", "description": desc}
}

func propNum(desc string) interface{} {
	return map[string]interface{}{"type": "number", "description": desc}
}

func propBool(desc string) interface{} {
	return map[string]interface{}{"type": "boolean", "description": desc}
}

func propAny(desc string) interface{} {
	return map[string]interface{}{"description": desc}
}

// toolDelete calls DELETE on path and returns pretty JSON.
func (s *mcpServer) toolDelete(path string) (string, error) {
	data, err := s.client.RawDelete(path)
	if err != nil {
		return "", err
	}
	return prettyJSON(data), nil
}
