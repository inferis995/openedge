package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// seen records what the fake API received.
type seen struct {
	mu      sync.Mutex
	method  string
	path    string
	org     string
	ctype   string
	body    map[string]interface{}
	fields  map[string]string
	file    string
	fileNam string
}

func fakeAPI(t *testing.T, reply string) (*httptest.Server, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.method, s.path, s.org, s.ctype = r.Method, r.URL.RequestURI(), r.Header.Get("X-Organization-ID"), r.Header.Get("Content-Type")
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err == nil {
			s.fields = map[string]string{}
			for k, v := range r.MultipartForm.Value {
				s.fields[k] = v[0]
			}
			if fh := r.MultipartForm.File["file"]; len(fh) == 1 {
				f, _ := fh[0].Open()
				b, _ := io.ReadAll(f)
				s.file, s.fileNam = string(b), fh[0].Filename
			}
		} else {
			_ = json.NewDecoder(r.Body).Decode(&s.body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

func run(t *testing.T, args ...string) {
	t.Helper()
	defer resetFlags(rootCmd)
	rootCmd.SetArgs(args)
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
}

// resetFlags puts back the flags a run set: they live as long as the process,
// which in real use is one command.
func resetFlags(c *cobra.Command) {
	for _, fs := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
		fs.VisitAll(func(f *pflag.Flag) {
			if !f.Changed {
				return
			}
			switch v := f.Value.(type) {
			case fieldFlag:
				delete(v.into, v.field.name)
			case pflag.SliceValue:
				_ = v.Replace(nil)
			default:
				_ = f.Value.Set(f.DefValue)
			}
			f.Changed = false
		})
	}
	for _, sub := range c.Commands() {
		resetFlags(sub)
	}
}

func TestTagsImportSendsTheSheetAsTheImporterReadsIt(t *testing.T) {
	srv, s := fakeAPI(t, `{"rows":[],"created":3,"updated":0,"unchanged":0,"invalid":0,"applied":true}`)
	sheet := filepath.Join(t.TempDir(), "cariati.csv")
	if err := os.WriteFile(sheet, []byte("Nome;Indirizzo;Tipo;Percorso JSON\nP1_AN1;t/1/up;REAL;in7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, "tags", "import", "12", sheet, "--apply", "--url", srv.URL, "--token", "tok", "--org", "4")

	if s.method != "POST" || s.path != "/api/tags/import/file" || s.org != "4" {
		t.Errorf("sent %s %s org %q", s.method, s.path, s.org)
	}
	if s.fields["gateway_id"] != "12" || s.fields["apply"] != "true" {
		t.Errorf("form fields %v", s.fields)
	}
	if s.fileNam != "cariati.csv" || s.file == "" {
		t.Errorf("file %q (%d bytes)", s.fileNam, len(s.file))
	}
}

func TestSitesAndUsersAreCreatedInTheOrganizationGiven(t *testing.T) {
	srv, s := fakeAPI(t, `{"id":5,"name":"Sorical"}`)
	run(t, "sites", "create", "Sorical", "--url", srv.URL, "--token", "tok", "--org", "2")
	if s.body["org_id"] != float64(2) || s.body["name"] != "Sorical" || s.org != "2" {
		t.Errorf("site: %v (header %q)", s.body, s.org)
	}
	run(t, "users", "create", "--username", "mario", "--password", "a-long-password", "--url", srv.URL, "--token", "tok", "--org", "2")
	if s.body["org_id"] != float64(2) || s.body["role"] != "user" {
		t.Errorf("user: %v", s.body)
	}
}

func TestAPICommandPassesTheBodyThrough(t *testing.T) {
	srv, s := fakeAPI(t, `{"ok":true}`)
	run(t, "api", "put", "organizations/3/mfa-required", `{"mfa_required":true}`, "--url", srv.URL, "--token", "tok")
	if s.method != "PUT" || s.path != "/organizations/3/mfa-required" || s.body["mfa_required"] != true || s.ctype != "application/json" {
		t.Errorf("sent %s %s %v %q", s.method, s.path, s.body, s.ctype)
	}
}

// Limiting an account keeps its name and its organization, which the API
// replaces with what it is given.
func TestUsersLimitKeepsTheRestOfTheUser(t *testing.T) {
	var body map[string]interface{}
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `[{"id":7,"username":"mario","full_name":"Mario Rossi","org_id":2,"site_ids":[],"area_ids":[]}]`)
			return
		}
		path = r.Method + " " + r.URL.Path
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = io.WriteString(w, `{"id":7,"username":"mario","site_ids":[1],"area_ids":[3]}`)
	}))
	defer srv.Close()
	limit := func(args ...string) string {
		userSites, userAreas, userAll = nil, nil, false
		run(t, append([]string{"users", "limit", "--url", srv.URL, "--token", "tok"}, args...)...)
		b, _ := json.Marshal(body)
		return path + " " + string(b)
	}
	if got := limit("mario", "--site", "1", "--area", "3"); got != `PUT /api/users/7 {"area_ids":[3],"full_name":"Mario Rossi","org_id":2,"site_ids":[1]}` {
		t.Error(got)
	}
	if got := limit("7", "--all"); got != `PUT /api/users/7 {"area_ids":[],"full_name":"Mario Rossi","org_id":2,"site_ids":[]}` {
		t.Error(got)
	}
	if got := limitsOf(map[string]interface{}{"site_ids": []interface{}{1.0, 2.0}, "area_ids": []interface{}{3.0}}); got != "sites 1,2; areas 3" {
		t.Error(got)
	}
	if got := limitsOf(map[string]interface{}{}); got != "everything" {
		t.Error(got)
	}
}
