package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/version"
)

// Client is the OpenEdge REST API client.
type Client struct {
	baseURL    string
	token      string
	orgID      int
	kind       string // "mcp" for the MCP server, see AsClient
	httpClient *http.Client
}

// OrgID is the organization this client acts for, 0 when none is configured.
func (c *Client) OrgID() int { return c.orgID }

// New creates a new API client.
func New(baseURL, token string, orgID int) *Client {
	return NewWithOptions(baseURL, token, orgID, false)
}

// NewWithOptions creates a new API client with extra options.
// insecure=true skips TLS certificate verification (useful for on-prem self-signed certs).
func NewWithOptions(baseURL, token string, orgID int, insecure bool) *Client {
	transport := http.DefaultTransport
	if insecure {
		transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		}
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		orgID:   orgID,
		httpClient: &http.Client{
			Timeout:   30 * time.Second,
			Transport: transport,
		},
	}
}

// StatusError is a non-2xx answer from the API, carrying the status code.
//
// The code matters to one caller in particular: the MCP server over HTTP has to
// tell "your token is no longer valid" apart from every other failure, because
// the first is something the client can fix by refreshing and the rest are not.
// A formatted string could not be asked that question.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	if mod, ok := ModuleDisabled(e); ok {
		return fmt.Sprintf("module %q is switched off for this organization: its commands and tools are unavailable "+
			"until a global administrator switches it on (openedge orgs modules <org-id> --enable %s, or the MCP tool set_org_modules)",
			mod, mod)
	}
	msg, code := e.Reason()
	head := fmt.Sprintf("API error %d", e.Code)
	if code != "" {
		head += " (" + code + ")"
	}
	if msg == "organization context required" { // a global administrator belongs to none
		msg += ": say which one, with --org or the org_id of a tool"
	}
	return head + ": " + msg + e.details()
}

// details is what the answer carries besides its message (the conflicts of a
// refused move, the rows of a file too big): the way out is often there.
func (e *StatusError) details() string {
	rest := map[string]json.RawMessage{}
	if json.Unmarshal([]byte(e.Body), &rest) != nil || rest["error"] == nil {
		return ""
	}
	delete(rest, "error")
	delete(rest, "code")
	delete(rest, "tag_ids") // the message names them
	if len(rest) == 0 {
		return ""
	}
	data, err := json.Marshal(rest)
	if err != nil {
		return ""
	}
	return " " + cut(string(data), 2000)
}

// Reason is what the API said went wrong, and the code a program can act on
// ("file_too_big") when it gave one. An answer that is not the API's, a
// proxy's page, is cut to what a person would read of it.
func (e *StatusError) Reason() (msg, code string) {
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal([]byte(e.Body), &body) == nil && body.Error != "" {
		return body.Error, body.Code
	}
	return cut(strings.TrimSpace(e.Body), 300), ""
}

func cut(s string, runes int) string {
	if r := []rune(s); len(r) > runes {
		return string(r[:runes]) + "…"
	}
	return s
}

// ErrorCode is the API's code for err ("name_taken"), or nothing.
func ErrorCode(err error) string {
	var se *StatusError
	if !errors.As(err, &se) {
		return ""
	}
	_, code := se.Reason()
	return code
}

// ModuleDisabled reports whether err is the core API refusing a vertical
// module the organization switched off (403 with code "module_disabled"),
// and which module. A body already reduced to its "error" text (Request)
// is recognized by that text.
func ModuleDisabled(err error) (string, bool) {
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusForbidden {
		return "", false
	}
	var body struct {
		Code   string `json:"code"`
		Module string `json:"module"`
	}
	if json.Unmarshal([]byte(se.Body), &body) == nil && body.Code == "module_disabled" && body.Module != "" {
		return body.Module, true
	}
	const pfx = "module '"
	if strings.HasPrefix(se.Body, pfx) {
		if end := strings.Index(se.Body[len(pfx):], "'"); end > 0 && strings.Contains(se.Body, "is disabled for this organization") {
			return se.Body[len(pfx) : len(pfx)+end], true
		}
	}
	return "", false
}

// Unauthorized reports whether err came back as 401.
func Unauthorized(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Code == http.StatusUnauthorized
}

// WithToken returns a copy of the client that authenticates as somebody else.
//
// The underlying *http.Client is shared on purpose: over the HTTP transport a
// fresh caller arrives on every request, and giving each one its own client
// would throw away the connection pool to the core API.
func (c *Client) WithToken(token string, orgID int) *Client {
	clone := *c
	clone.token = token
	clone.orgID = orgID
	return &clone
}

// ClientHeader names the kind of client on every request.
const ClientHeader = "X-OpenEdge-Client"

// AsClient returns a copy of the client that says, on every request, what
// kind of client it is. The MCP server says "mcp": the core API then never
// accepts an electronic signature from it, whatever a tool call carries
// (signatures need a person re-entering their password, docs/modules/COMPLIANCE.md).
func (c *Client) AsClient(name string) *Client {
	clone := *c
	clone.kind = name
	return &clone
}

// WithOrg returns a copy of the client that names another organization in
// X-Organization-ID. The core API still decides whether the token may see it.
func (c *Client) WithOrg(orgID int) *Client {
	clone := *c
	clone.orgID = orgID
	return &clone
}

// WithTimeout returns a copy of the client that waits longer, or less, for an
// answer, its body included. 0: as long as it takes.
func (c *Client) WithTimeout(d time.Duration) *Client {
	clone := *c
	hc := *c.httpClient
	hc.Timeout = d
	clone.httpClient = &hc
	return &clone
}

// roundTrip sends body as it is, with the client's credentials.
func (c *Client) roundTrip(ctx context.Context, method, path string, body []byte, contentType string) (*http.Response, error) {
	var in io.Reader
	if body != nil {
		in = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, in)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.orgID > 0 {
		req.Header.Set("X-Organization-ID", strconv.Itoa(c.orgID))
	}
	// The history of a tag's changes records which program made them.
	kind := "cli"
	if c.kind != "" {
		kind = c.kind
		req.Header.Set(ClientHeader, c.kind)
	}
	req.Header.Set("User-Agent", "openedge-"+kind+"/"+version.String())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	return resp, nil
}

// Send makes a request and returns the response, its body still to be read
// and closed by the caller. A refusal is a StatusError with the whole answer.
func (c *Client) Send(ctx context.Context, method, path string, body interface{}) (*http.Response, error) {
	var data []byte
	contentType := ""
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		contentType = "application/json"
	}
	resp, err := c.roundTrip(ctx, method, path, data, contentType)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		return nil, &StatusError{Code: resp.StatusCode, Body: string(data)}
	}
	return resp, nil
}

// Fetch makes a request and reads the whole answer.
func (c *Client) Fetch(ctx context.Context, method, path string, body interface{}) ([]byte, http.Header, error) {
	resp, err := c.Send(ctx, method, path, body)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("read response: %w", err)
	}
	return data, resp.Header, nil
}

// Request executes an HTTP request, setting auth headers.
// body may be nil. If result is non-nil the response JSON is decoded into it.
func (c *Client) Request(method, path string, body, result interface{}) error {
	data, _, err := c.Fetch(context.Background(), method, path, body)
	if err != nil {
		return err
	}
	if result != nil && len(data) > 0 {
		if err := json.Unmarshal(data, result); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// Get executes a GET request.
func (c *Client) Get(path string, result interface{}) error {
	return c.Request("GET", path, nil, result)
}

// Post executes a POST request.
func (c *Client) Post(path string, body, result interface{}) error {
	return c.Request("POST", path, body, result)
}

// Put executes a PUT request.
func (c *Client) Put(path string, body, result interface{}) error {
	return c.Request("PUT", path, body, result)
}

// RawGet executes a GET and returns the raw bytes.
func (c *Client) RawGet(path string) ([]byte, error) {
	data, _, err := c.Fetch(context.Background(), http.MethodGet, path, nil)
	return data, err
}

// RawPost executes a POST and returns the raw bytes.
func (c *Client) RawPost(path string, body interface{}) ([]byte, error) {
	data, _, err := c.Fetch(context.Background(), http.MethodPost, path, body)
	return data, err
}

// LoginRequest is the payload for POST /api/auth/login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is returned by POST /api/auth/login.
type LoginResponse struct {
	Token            string `json:"token"`
	MFARequired      bool   `json:"mfa_required"`
	MFAToken         string `json:"mfa_token"`
	MFASetupRequired bool   `json:"mfa_setup_required"`
	User             struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
		OrgID    *int   `json:"org_id"`
	} `json:"user"`
}

// Login authenticates and returns a JWT token.
func Login(baseURL, username, password string) (LoginResponse, error) {
	return LoginWithOptions(baseURL, username, password, false)
}

// LoginWithOptions authenticates with optional TLS skip (for on-prem self-signed certs).
func LoginWithOptions(baseURL, username, password string, insecure bool) (LoginResponse, error) {
	transport := http.DefaultTransport
	if insecure {
		transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		}
	}
	httpClient := &http.Client{Timeout: 15 * time.Second, Transport: transport}

	payload, _ := json.Marshal(LoginRequest{Username: username, Password: password})
	url := strings.TrimRight(baseURL, "/") + "/api/auth/login"

	resp, err := httpClient.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		return LoginResponse{}, fmt.Errorf("login request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return LoginResponse{}, fmt.Errorf("read login response: %w", err)
	}

	if resp.StatusCode != 200 {
		var errBody map[string]interface{}
		if json.Unmarshal(data, &errBody) == nil {
			if msg, ok := errBody["error"].(string); ok {
				return LoginResponse{}, fmt.Errorf("login failed: %s", msg)
			}
		}
		return LoginResponse{}, fmt.Errorf("login failed (HTTP %d): %s", resp.StatusCode, string(data))
	}

	var loginResp LoginResponse
	if err := json.Unmarshal(data, &loginResp); err != nil {
		return LoginResponse{}, fmt.Errorf("decode login response: %w", err)
	}

	return loginResp, nil
}

// VerifyMFA exchanges a mfa_token + TOTP/recovery code for a full JWT.
func VerifyMFA(baseURL, mfaToken, code string, insecure bool) (LoginResponse, error) {
	transport := http.DefaultTransport
	if insecure {
		transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		}
	}
	httpClient := &http.Client{Timeout: 15 * time.Second, Transport: transport}

	payload, _ := json.Marshal(map[string]string{"mfa_token": mfaToken, "code": code})
	apiURL := strings.TrimRight(baseURL, "/") + "/api/auth/mfa/verify"

	resp, err := httpClient.Post(apiURL, "application/json", bytes.NewReader(payload))
	if err != nil {
		return LoginResponse{}, fmt.Errorf("MFA verify request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return LoginResponse{}, fmt.Errorf("read MFA response: %w", err)
	}

	if resp.StatusCode != 200 {
		var errBody map[string]interface{}
		if json.Unmarshal(data, &errBody) == nil {
			if msg, ok := errBody["error"].(string); ok {
				return LoginResponse{}, fmt.Errorf("MFA failed: %s", msg)
			}
		}
		return LoginResponse{}, fmt.Errorf("MFA failed (HTTP %d)", resp.StatusCode)
	}

	var r LoginResponse
	if err := json.Unmarshal(data, &r); err != nil {
		return LoginResponse{}, fmt.Errorf("decode MFA response: %w", err)
	}
	return r, nil
}

// RawPut executes a PUT and returns the raw bytes.
func (c *Client) RawPut(path string, body interface{}) ([]byte, error) {
	data, _, err := c.Fetch(context.Background(), http.MethodPut, path, body)
	return data, err
}

// RawDelete executes a DELETE and returns the raw bytes.
func (c *Client) RawDelete(path string) ([]byte, error) {
	data, _, err := c.Fetch(context.Background(), http.MethodDelete, path, nil)
	return data, err
}

// GetPage executes a GET of one page of a list and returns it with the number
// of items on all the pages (X-Total-Count; -1 when the answer does not say).
func (c *Client) GetPage(path string) ([]byte, int, error) {
	data, header, err := c.Fetch(context.Background(), http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	total, err := strconv.Atoi(header.Get("X-Total-Count"))
	if err != nil {
		total = -1
	}
	return data, total, nil
}

// Do sends body as is, with the given content type, and returns the response
// bytes, also those of a refusal. It is what a request the typed helpers cannot
// express goes through: a multipart upload, or a call typed by hand on the
// command line.
func (c *Client) Do(method, path string, body []byte, contentType string) ([]byte, error) {
	resp, err := c.roundTrip(context.Background(), method, path, body, contentType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return data, &StatusError{Code: resp.StatusCode, Body: string(data)}
	}
	return data, nil
}
