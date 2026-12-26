package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Every path the browser calls must be a path the server answers.
//
// A chart whose data is a 404 looks exactly like a plant with no data, so
// nothing fails loudly. No unit test on either side sees it (each half is
// consistent with itself), and the acceptance suite exercises the paths
// somebody thought to write a test for. The list comes from the frontend's own
// sources instead.

var (
	// Matches api.get('/x'), api.get<T>('/x'), api.post(`/x/${id}`).
	callRe = regexp.MustCompile(
		"\\bapi\\.(get|post|put|patch|delete)\\s*(?:<[^()]*>)?\\(\\s*[`'\"]([^`'\"]+)[`'\"]")
	// Matches someGroup := parent.Group("/prefix").
	groupRe = regexp.MustCompile(`(\w+)\s*:?=\s*(\w+)\.Group\(\s*"([^"]*)"`)
	// Matches group.GET("/path", handler).
	routeRe = regexp.MustCompile(`(\w+)\.(GET|POST|PUT|PATCH|DELETE|Any)\(\s*"([^"]*)"`)
	// Matches ${...} in a template literal, and :id / *filepath in a Gin route.
	interpRe = regexp.MustCompile(`\$\{[^}]*\}`)
	paramRe  = regexp.MustCompile(`:[A-Za-z_][A-Za-z0-9_]*`)
)

type call struct {
	method, path, file string
}

// frontendCalls collects every API path the web UI asks for.
func frontendCalls(t *testing.T, root string) []call {
	t.Helper()
	var calls []call
	seen := map[string]bool{}

	src := filepath.Join(root, "services", "web-ui", "src")
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if ext := filepath.Ext(path); ext != ".ts" && ext != ".tsx" {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range callRe.FindAllStringSubmatch(string(body), -1) {
			p := interpRe.ReplaceAllString(m[2], ":p")
			if i := strings.Index(p, "?"); i >= 0 {
				p = p[:i]
			}
			if !strings.HasPrefix(p, "/") {
				continue // a computed path; nothing to compare against
			}
			rel, _ := filepath.Rel(root, path)
			key := m[1] + " " + p
			if seen[key] {
				continue
			}
			seen[key] = true
			calls = append(calls, call{strings.ToUpper(m[1]), "/api" + p, rel})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the web UI sources: %v", err)
	}
	return calls
}

// backendRoutes resolves the routes core-api registers, following group
// nesting: main.go and the files that register a part of the API from the
// router (mes.go). Group variables must be unique across those files.
func backendRoutes(t *testing.T, root string) map[string][]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "services", "core-api", "*.go"))
	if err != nil {
		t.Fatalf("listing core-api: %v", err)
	}
	var sb strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f) // #nosec G304 -- the repository's own sources
		if err != nil {
			t.Fatalf("reading %s: %v", f, err)
		}
		sb.Write(raw)
		sb.WriteByte('\n')
	}
	body := sb.String()

	prefix := map[string]string{"router": "", "r": ""}
	// Groups are declared before they are used, and a group may nest in
	// another; two passes settle the chain without needing to model scope.
	for range 3 {
		for _, m := range groupRe.FindAllStringSubmatch(body, -1) {
			if p, ok := prefix[m[2]]; ok {
				prefix[m[1]] = p + m[3]
			}
		}
	}

	routes := map[string][]string{}
	for _, m := range routeRe.FindAllStringSubmatch(body, -1) {
		base, ok := prefix[m[1]]
		if !ok {
			continue // not a router group we resolved: a helper, or a mock
		}
		full := base + m[3]
		if full == "" {
			full = "/"
		}
		method := strings.ToUpper(m[2])
		routes[method] = append(routes[method], full)
		if method == "ANY" {
			for _, verb := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
				routes[verb] = append(routes[verb], full)
			}
		}
	}
	return routes
}

// matches reports whether a concrete path is served by a registered route,
// treating :params and *wildcards the way Gin does.
func matches(path string, route string) bool {
	got := strings.Split(strings.Trim(path, "/"), "/")
	want := strings.Split(strings.Trim(route, "/"), "/")

	if n := len(want); n > 0 && strings.HasPrefix(want[n-1], "*") {
		if len(got) < n-1 {
			return false
		}
		want, got = want[:n-1], got[:n-1]
	} else if len(got) != len(want) {
		return false
	}

	for i := range want {
		if want[i] == got[i] || paramRe.MatchString(want[i]) || got[i] == ":p" {
			continue
		}
		return false
	}
	return true
}

func TestEveryFrontendCallHasARoute(t *testing.T) {
	root := repoRoot(t)

	calls := frontendCalls(t, root)
	if len(calls) < 50 {
		t.Fatalf("only found %d API calls in the web UI — the extractor is broken, "+
			"and a broken extractor passes this test forever", len(calls))
	}

	routes := backendRoutes(t, root)
	if len(routes["GET"]) < 50 {
		t.Fatalf("only resolved %d GET routes from main.go — the parser is broken", len(routes["GET"]))
	}

	var orphans []string
	for _, c := range calls {
		found := false
		for _, r := range routes[c.method] {
			if matches(c.path, r) {
				found = true
				break
			}
		}
		if !found {
			orphans = append(orphans, c.method+" "+c.path+"   ("+c.file+")")
		}
	}

	if len(orphans) > 0 {
		sort.Strings(orphans)
		t.Fatalf("%d call(s) from the web UI reach no route in core-api — each one is a 404 "+
			"the user sees as a page that does not work:\n  %s",
			len(orphans), strings.Join(orphans, "\n  "))
	}
}

// The POST routes a read-only token may use, all of them: one that is renamed
// must not stay behind in the list, and one that is added is looked at here.
func TestPostRoutesOfAReadOnlyToken(t *testing.T) {
	var got []string
	for _, route := range backendRoutes(t, repoRoot(t))["POST"] {
		if middleware.ReadsOnly("POST", route) {
			got = append(got, route)
		}
	}
	sort.Strings(got)
	want := []string{
		"/api/calculated-tags/test",
		"/api/compliance/integrity/proofs/:id/verify",
		"/api/engineering/bacnet/preview", "/api/engineering/delete/preview", "/api/engineering/ede/preview",
		"/api/engineering/haystack/preview", "/api/engineering/preview", "/api/engineering/rename/preview",
		"/api/gateways/:id/browse", "/api/gateways/:id/test",
		"/api/history/analysis", "/api/history/export", "/api/history/query",
		"/api/i3x/v1/properties/values",
		"/api/reports/archive/:id/link",
		"/api/rules/test",
		"/api/tenant-billing/preview",
	}
	if !slices.Equal(got, want) {
		t.Errorf("a read-only token may use\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The CLI, which is also the MCP server, calls the same API.
//
// This catches a path whose shape the server does not serve at all. It does
// not catch a wrong word where a route has a parameter ("/api/tags/nonsense"
// is "/api/tags/:id" to a router), nor a wrong method: the CLI builds most
// paths in a variable before it sends them.
func cliCalls(t *testing.T, root string) []call {
	t.Helper()

	// Literals and format strings alike: fmt.Sprintf("/api/tags/%d", id).
	pathRe := regexp.MustCompile(`"(/api/[^"]*)"`)
	verbRe := regexp.MustCompile(`%[sdvq]`)

	var calls []call
	seen := map[string]bool{}

	cli := filepath.Join(root, "services", "cli")
	err := filepath.Walk(cli, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Ext(path) != ".go" {
			return err
		}
		// Test files describe what the server should do, not what the CLI calls.
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range pathRe.FindAllStringSubmatch(string(body), -1) {
			p := verbRe.ReplaceAllString(m[1], ":p")
			if i := strings.Index(p, "?"); i >= 0 {
				p = p[:i]
			}
			// A path ending in "/" or "-" is a concatenation prefix —
			// "/api/tags/" + id — so the id is the segment that follows.
			if strings.HasSuffix(p, "/") || strings.HasSuffix(p, "-") {
				p += ":p"
			}
			rel, _ := filepath.Rel(root, path)
			if seen[p] {
				continue
			}
			seen[p] = true
			calls = append(calls, call{"ANY", p, rel})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the CLI sources: %v", err)
	}
	return calls
}

func TestEveryCLICallHasARoute(t *testing.T) {
	root := repoRoot(t)

	calls := cliCalls(t, root)
	if len(calls) < 20 {
		t.Fatalf("only found %d API paths in the CLI — the extractor is broken, and a broken "+
			"extractor passes this test forever", len(calls))
	}

	routes := backendRoutes(t, root)
	var all []string
	for _, verb := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		all = append(all, routes[verb]...)
	}
	if len(all) < 100 {
		t.Fatalf("only resolved %d routes from main.go — the parser is broken", len(all))
	}

	var orphans []string
	for _, c := range calls {
		found := false
		for _, r := range all {
			if matches(c.path, r) {
				found = true
				break
			}
		}
		if !found {
			orphans = append(orphans, c.path+"   ("+c.file+")")
		}
	}

	if len(orphans) > 0 {
		sort.Strings(orphans)
		t.Fatalf("%d path(s) the CLI calls reach no route in core-api — each one is a command "+
			"that fails, or an MCP tool that hands the model a 404:\n  %s",
			len(orphans), strings.Join(orphans, "\n  "))
	}
}

// docCalls collects every endpoint the documentation and the skills name:
// "GET /api/x", with {id}, <id>, $ID or :id for a parameter.
func docCalls(t *testing.T, root string) []call {
	t.Helper()
	endpointRe := regexp.MustCompile(`\b(GET|POST|PUT|PATCH|DELETE)((?:/(?:GET|POST|PUT|PATCH|DELETE))*) +(/api/[^\s` + "`" + `"'|,;)]*)`)
	placeholderRe := regexp.MustCompile(`^(\{.*\}|<.*>|\$.*|:.*|[0-9]+|…|\.\.\.)$`)
	var calls []call
	for _, dir := range []string{"docs", ".claude/skills", "README.md"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || filepath.Ext(path) != ".md" {
				return err
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			for _, m := range endpointRe.FindAllStringSubmatch(string(body), -1) {
				p, _, _ := strings.Cut(m[3], "?")
				if p, _, _ = strings.Cut(p, "["); strings.HasPrefix(p, "/api/v2/") {
					continue // an optional part; and the paths of an ERP, not ours
				}
				parts := strings.Split(strings.TrimRight(p, "/.:*_"), "/")
				for i := range parts {
					if placeholderRe.MatchString(parts[i]) {
						parts[i] = ":p"
					}
				}
				for _, verb := range strings.Split(m[1]+m[2], "/") {
					calls = append(calls, call{verb, strings.Join(parts, "/"), rel})
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}
	return calls
}

func TestEveryDocumentedEndpointIsARoute(t *testing.T) {
	root := repoRoot(t)
	calls := docCalls(t, root)
	if len(calls) < 200 {
		t.Fatalf("only found %d endpoints in the documentation: the extractor is broken", len(calls))
	}
	routes := backendRoutes(t, root)
	missing := map[string]bool{}
	for _, c := range calls {
		if !slices.ContainsFunc(routes[c.method], func(route string) bool { return matches(c.path, route) }) {
			missing[c.method+" "+c.path+"   ("+c.file+")"] = true
		}
	}
	if len(missing) > 0 {
		list := make([]string, 0, len(missing))
		for m := range missing {
			list = append(list, m)
		}
		sort.Strings(list)
		t.Fatalf("%d documented endpoint(s) the server does not have:\n  %s", len(list), strings.Join(list, "\n  "))
	}
}

// The history refuses a parameter it does not know, so an example that has a
// wrong one is an error for who copies it. What they are is in the Swagger
// specification.
func TestTheHistoryExamplesHaveRealParameters(t *testing.T) {
	root := repoRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "docs", "reference", "api", "swagger.json"))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct{ Name, In string }
		}
	}
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatal(err)
	}
	example := regexp.MustCompile(`(/api/history/[a-z]+)\?([^\s"'` + "`" + `)|]+)`)
	checked := 0
	for _, dir := range []string{"docs", ".claude/skills", "README.md"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || filepath.Ext(path) != ".md" {
				return err
			}
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			for _, m := range example.FindAllStringSubmatch(string(text), -1) {
				known := map[string]bool{}
				for _, p := range spec.Paths[m[1]]["get"].Parameters {
					known[p.Name] = p.In == "query"
				}
				for _, pair := range strings.Split(m[2], "&") {
					name, _, _ := strings.Cut(pair, "=")
					checked++
					if !known[name] {
						t.Errorf("%s: %s has no parameter %q", rel, m[1], name)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}
	if checked < 20 {
		t.Errorf("only %d parameters found: the extractor is broken", checked)
	}
}
