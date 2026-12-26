package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStatusErrorSaysWhyOnce(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":"a view with this name exists","code":"name_taken"}`: "API error 409 (name_taken): a view with this name exists",
		`{"error":"Tag not found"}`:                                    "API error 409: Tag not found",
		`{"error":"organization context required"}`:                    "API error 409: organization context required: say which one, with --org or the org_id of a tool",
		`{"error":"too many rows","code":"file_too_big","rows":9}`:     `API error 409 (file_too_big): too many rows {"rows":9}`,
		"<html>Bad gateway</html>\n":                                   "API error 409: <html>Bad gateway</html>",
	} {
		if got := (&StatusError{Code: 409, Body: body}).Error(); got != want {
			t.Errorf("%s:\n got %s\nwant %s", body, got, want)
		}
	}
	if got := (&StatusError{Code: 502, Body: strings.Repeat("x", 5000)}).Error(); len(got) > 400 {
		t.Errorf("a proxy's page is not cut: %d bytes", len(got))
	}
	if got := ErrorCode(&StatusError{Code: 409, Body: `{"error":"x","code":"name_taken"}`}); got != "name_taken" {
		t.Errorf("code %q", got)
	}
}

func TestFetchSendsWhoAsksAndGivesTheAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-Organization-ID") != "7" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/slow" {
			time.Sleep(200 * time.Millisecond)
		}
		in, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Rows", "3")
		_, _ = w.Write(append([]byte(r.Method+" "+r.Header.Get("Content-Type")+" "), in...))
	}))
	defer srv.Close()
	c := New(srv.URL, "tok", 7)
	data, head, err := c.Fetch(context.Background(), http.MethodPost, "/x", map[string]int{"a": 1})
	if err != nil || string(data) != `POST application/json {"a":1}` || head.Get("X-Rows") != "3" {
		t.Fatalf("%s %v %v", data, head, err)
	}
	if data, _, err = c.Fetch(context.Background(), http.MethodGet, "/x", nil); err != nil || string(data) != "GET  " {
		t.Fatalf("a GET has no body: %q %v", data, err)
	}
	if _, _, err := c.WithToken("other", 7).Fetch(context.Background(), http.MethodGet, "/x", nil); !Unauthorized(err) {
		t.Fatalf("refused: %v", err)
	}
	if _, _, err := c.WithTimeout(50*time.Millisecond).Fetch(context.Background(), http.MethodGet, "/slow", nil); err == nil {
		t.Fatal("the timeout of the copy is not used")
	}
	if _, _, err := c.Fetch(context.Background(), http.MethodGet, "/slow", nil); err != nil {
		t.Fatalf("the original client's timeout changed: %v", err)
	}
}

func TestClientSaysWhoItIsAndForWhom(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header
		w.Header().Set("X-Total-Count", "2431")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	cli := New(srv.URL, "tok", 4)
	if _, total, err := cli.GetPage("/x"); err != nil || total != 2431 {
		t.Errorf("total %d %v", total, err)
	}
	if ua := got.Get("User-Agent"); !strings.HasPrefix(ua, "openedge-cli/") || got.Get(ClientHeader) != "" ||
		got.Get("X-Organization-ID") != "4" || got.Get("Authorization") != "Bearer tok" {
		t.Errorf("the CLI sends %v", got)
	}
	if err := cli.AsClient("mcp").WithOrg(5).Post("/x", map[string]int{"a": 1}, nil); err != nil {
		t.Fatal(err)
	}
	if ua := got.Get("User-Agent"); !strings.HasPrefix(ua, "openedge-mcp/") || got.Get(ClientHeader) != "mcp" || got.Get("X-Organization-ID") != "5" {
		t.Errorf("the MCP server sends %v", got)
	}
}
