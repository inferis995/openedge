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
)

// Client is the OpenEdge REST API client.
type Client struct {
	baseURL    string
	token      string
	orgID      int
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
	return fmt.Sprintf("API error %d: %s", e.Code, e.Body)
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

// clientTransport adds ClientHeader to every request.
type clientTransport struct {
	base http.RoundTripper
	name string
}

func (t clientTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(ClientHeader, t.name)
	return t.base.RoundTrip(r)
}

// AsClient returns a copy of the client that says, on every request, what
// kind of client it is. The MCP server says "mcp": the core API then never
// accepts an electronic signature from it, whatever a tool call carries
// (signatures need a person re-entering their password, docs/modules/COMPLIANCE.md).
func (c *Client) AsClient(name string) *Client {
	clone := *c
	hc := *c.httpClient
	base := hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	hc.Transport = clientTransport{base: base, name: name}
	clone.httpClient = &hc
	return &clone
}

// WithOrg returns a copy of the client that names another organization in
// X-Organization-ID. The core API still decides whether the token may see it.
func (c *Client) WithOrg(orgID int) *Client {
	clone := *c
	clone.orgID = orgID
	return &clone
}

// Request executes an HTTP request, setting auth headers.
// body may be nil. If result is non-nil the response JSON is decoded into it.
func (c *Client) Request(method, path string, body, result interface{}) error {
	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
		reqBody = bytes.NewReader(data)
	}

	url := c.baseURL + path
	req, err := http.NewRequest(method, url, reqBody)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	if c.orgID > 0 {
		req.Header.Set("X-Organization-ID", strconv.Itoa(c.orgID))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	respData, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Prefer the API's own message when it sent one.
		body := string(respData)
		var errBody map[string]interface{}
		if json.Unmarshal(respData, &errBody) == nil {
			if msg, ok := errBody["error"].(string); ok {
				body = msg
			}
		}
		return &StatusError{Code: resp.StatusCode, Body: body}
	}

	if result != nil && len(respData) > 0 {
		if err := json.Unmarshal(respData, result); err != nil {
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
	url := c.baseURL + path
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if c.orgID > 0 {
		req.Header.Set("X-Organization-ID", strconv.Itoa(c.orgID))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{Code: resp.StatusCode, Body: string(data)}
	}
	return data, nil
}

// RawPost executes a POST and returns the raw bytes.
func (c *Client) RawPost(path string, body interface{}) ([]byte, error) {
	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reqBody = bytes.NewReader(data)
	}
	url := c.baseURL + path
	req, err := http.NewRequest("POST", url, reqBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	if c.orgID > 0 {
		req.Header.Set("X-Organization-ID", strconv.Itoa(c.orgID))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{Code: resp.StatusCode, Body: string(data)}
	}
	return data, nil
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

// RawDelete executes a DELETE and returns the raw bytes.
//
// Present because the MCP server can now remove things — a tag,
// a mimic page — and an agent that can create without being able to
// delete leaves a plant model that only ever grows.
func (c *Client) RawDelete(path string) ([]byte, error) {
	req, err := http.NewRequest("DELETE", c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if c.orgID > 0 {
		req.Header.Set("X-Organization-ID", strconv.Itoa(c.orgID))
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{Code: resp.StatusCode, Body: string(data)}
	}
	return data, nil
}

// Do sends body as is, with the given content type, and returns the response
// bytes. It is what a request the typed helpers cannot express goes through:
// a multipart upload, or a call typed by hand on the command line.
func (c *Client) Do(method, path string, body []byte, contentType string) ([]byte, error) {
	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, c.baseURL+path, reqBody)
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
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := string(data)
		var errBody map[string]interface{}
		if json.Unmarshal(data, &errBody) == nil {
			if m, ok := errBody["error"].(string); ok {
				msg = m
			}
		}
		return data, &StatusError{Code: resp.StatusCode, Body: msg}
	}
	return data, nil
}
