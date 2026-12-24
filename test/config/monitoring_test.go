package config

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Monitoring that is wrong is silent. A rule on a metric nobody exports is
// valid PromQL that never fires, a panel on one is an empty chart, and both
// shipped for months: half the Operations dashboard asked for http_* and
// mosquitto_* metrics that do not exist. promtool cannot see it — it knows the
// language, not the exporters — so these tests do. What the rules do with the
// metrics is tested in monitoring/tests (make monitoring-check).

type alertRule struct {
	Alert       string            `yaml:"alert"`
	Expr        string            `yaml:"expr"`
	Labels      map[string]string `yaml:"labels"`
	Annotations map[string]string `yaml:"annotations"`
}

func alertRules(t *testing.T, root string) []alertRule {
	t.Helper()
	var f struct {
		Groups []struct {
			Rules []alertRule `yaml:"rules"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal([]byte(read(t, root, "monitoring/alert.rules.yml")), &f); err != nil {
		t.Fatal(err)
	}
	var out []alertRule
	for _, g := range f.Groups {
		out = append(out, g.Rules...)
	}
	if len(out) < 10 {
		t.Fatalf("only %d alert rules found", len(out))
	}
	return out
}

func read(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const runbook = "https://github.com/inferis995/openedge/blob/master/docs/deploy/MONITORING.md#"

// Whoever is woken at three in the morning gets a sentence and a page that says
// what to do; and every rule has a unit test.
func TestEveryAlertSaysWhatToDo(t *testing.T) {
	root := repoRoot(t)
	doc := read(t, root, "docs/deploy/MONITORING.md")
	headings := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^#+ (\w+)$`).FindAllStringSubmatch(doc, -1) {
		headings[strings.ToLower(m[1])] = true
	}
	var tests strings.Builder
	files, err := filepath.Glob(filepath.Join(root, "monitoring", "tests", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no unit tests of the rules: %v", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		tests.Write(b)
	}
	seen := map[string]bool{}
	for _, r := range alertRules(t, root) {
		if seen[r.Alert] {
			t.Errorf("%s is defined twice", r.Alert)
		}
		seen[r.Alert] = true
		switch r.Labels["severity"] {
		case "critical", "warning":
		case "none":
			if r.Alert != "Watchdog" {
				t.Errorf("%s: severity none is for the Watchdog only", r.Alert)
			}
		default:
			t.Errorf("%s: severity %q", r.Alert, r.Labels["severity"])
		}
		if r.Annotations["summary"] == "" || r.Annotations["description"] == "" {
			t.Errorf("%s has no summary or description", r.Alert)
		}
		anchor, ok := strings.CutPrefix(r.Annotations["runbook_url"], runbook)
		if !ok || !headings[anchor] {
			t.Errorf("%s: runbook_url %q is not a section of docs/deploy/MONITORING.md", r.Alert, r.Annotations["runbook_url"])
		}
		if !regexp.MustCompile(`alertname(="|: )` + r.Alert + `\b`).MatchString(tests.String()) {
			t.Errorf("%s has no unit test in monitoring/tests", r.Alert)
		}
	}
}

var (
	promString = regexp.MustCompile(`"(\\.|[^"\\])*"|'[^']*'`)
	promLabels = regexp.MustCompile(`\{[^}]*\}|\[[^\]]*\]|\b(by|without|on|ignoring|group_left|group_right)\s*\([^)]*\)`)
	promName   = regexp.MustCompile(`[a-zA-Z_:][a-zA-Z0-9_:]*(\s*\()?`)
	promNumber = regexp.MustCompile(`\b[0-9][0-9a-zA-Z.]*`) // and durations
	promWords  = regexp.MustCompile(`^(and|or|unless|offset|bool)$`)
	quotedName = regexp.MustCompile(`"(openedge_[a-z0-9_]+)"`)
)

// metricsIn lists the metrics a PromQL expression reads.
func metricsIn(expr string) []string {
	expr = promLabels.ReplaceAllString(promString.ReplaceAllString(expr, ""), " ")
	expr = promNumber.ReplaceAllString(expr, " ")
	var out []string
	for _, w := range promName.FindAllString(expr, -1) {
		if !strings.HasSuffix(w, "(") && !promWords.MatchString(w) {
			out = append(out, w)
		}
	}
	return out
}

// exportedMetrics is everything the stack exports: what our services declare,
// what monitoring/postgres-queries.yml adds, and what each third-party exporter
// answered when it was asked (monitoring/tests/exporter-metrics.txt).
func exportedMetrics(t *testing.T, root string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, l := range strings.Split(read(t, root, "monitoring/tests/exporter-metrics.txt"), "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			out[l] = true
		}
	}
	for _, dir := range []string{"internal", "services"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, m := range quotedName.FindAllStringSubmatch(string(b), -1) {
				out[m[1]] = true
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var queries map[string]struct {
		Metrics []map[string]struct {
			Usage string `yaml:"usage"`
		} `yaml:"metrics"`
	}
	if err := yaml.Unmarshal([]byte(read(t, root, "monitoring/postgres-queries.yml")), &queries); err != nil {
		t.Fatal(err)
	}
	for prefix, q := range queries {
		for _, columns := range q.Metrics {
			for name, c := range columns {
				if c.Usage != "LABEL" {
					out[prefix+"_"+name] = true
				}
			}
		}
	}
	return out
}

func TestRulesAndDashboardsReadMetricsThatExist(t *testing.T) {
	root := repoRoot(t)
	exported := exportedMetrics(t, root)
	check := func(where, expr string) {
		names := metricsIn(expr)
		if len(names) == 0 && !strings.Contains(expr, "vector(") {
			t.Errorf("%s: no metric found in %q", where, expr)
		}
		for _, name := range names {
			base := regexp.MustCompile(`_(bucket|count|sum)$`).ReplaceAllString(name, "")
			if !exported[name] && !exported[base] {
				t.Errorf("%s reads %s, which nothing exports", where, name)
			}
		}
	}
	for _, r := range alertRules(t, root) {
		check("alert "+r.Alert, r.Expr)
	}
	files, err := filepath.Glob(filepath.Join(root, "monitoring", "grafana", "dashboards", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no dashboards: %v", err)
	}
	for _, f := range files {
		var d struct {
			Panels []struct {
				Title   string `json:"title"`
				Type    string `json:"type"`
				Targets []struct {
					Expr string `json:"expr"`
				} `json:"targets"`
			} `json:"panels"`
		}
		if err := json.Unmarshal([]byte(read(t, root, strings.TrimPrefix(f, root+"/"))), &d); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, p := range d.Panels {
			if p.Type == "logs" {
				continue // LogQL
			}
			for _, target := range p.Targets {
				check(filepath.Base(f)+" / "+p.Title, target.Expr)
			}
		}
	}
}

func TestMetricsIn(t *testing.T) {
	got := strings.Join(metricsIn(`sum by (server) (rate(a_total{x="b_total", y!~"c.*"}[5m] offset 1w)) / on (server) (d_total - 1e9) > 0.8 or absent(e_f)`), " ")
	if got != "a_total d_total e_f" {
		t.Fatalf("%q", got)
	}
}

// A container whose log has no limit fills the disk, and the disk full stops
// the database. The drivers in the compose files are only built there:
// driver-manager starts them, with the limits in its LogConfig.
func TestEveryContainersLogIsBounded(t *testing.T) {
	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, "docker-compose*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	type service struct {
		Logging struct {
			Options map[string]string `yaml:"options"`
		} `yaml:"logging"`
	}
	parse := func(f string) map[string]service {
		var c struct {
			Services map[string]yaml.Node `yaml:"services"`
		}
		if err := yaml.Unmarshal([]byte(read(t, root, f)), &c); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out := map[string]service{}
		for name := range c.Services {
			node := c.Services[name]
			var s service
			if err := node.Decode(&s); err != nil {
				t.Fatalf("%s: %s: %v", f, name, err)
			}
			out[name] = s
		}
		return out
	}
	base := parse("docker-compose.yml")
	if len(base) < 10 {
		t.Fatalf("only %d services in docker-compose.yml", len(base))
	}
	for _, path := range files {
		f := filepath.Base(path)
		// Only Coolify's stands alone: the others are laid over the base.
		overlay := f != "docker-compose.yml" && f != "docker-compose.coolify.yml"
		for name, s := range parse(f) {
			if strings.HasPrefix(name, "driver-") && name != "driver-manager" {
				continue
			}
			if _, inBase := base[name]; overlay && inBase && s.Logging.Options == nil {
				continue
			}
			if s.Logging.Options["max-size"] == "" || s.Logging.Options["max-file"] == "" {
				t.Errorf("%s: %s has no max-size and max-file: its log grows until the disk is full", f, name)
			}
		}
	}
}

// A service keeps the configuration it started with. monitoring/reload.sh starts
// it again when a file changes, and has to know every file that is mounted.
func TestEveryMountedMonitoringFileIsReloaded(t *testing.T) {
	root := repoRoot(t)
	var compose struct {
		Services map[string]struct {
			Volumes []any `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(read(t, root, "docker-compose.yml")), &compose); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	_, list, _ := strings.Cut(read(t, root, "monitoring/reload.sh"), "<<'EOT'\n")
	for line := range strings.Lines(list) {
		fields := strings.Fields(line)
		for i := 1; i < len(fields); i++ {
			listed[fields[0]+" "+fields[i]] = true
		}
	}
	mounts := 0
	for name, service := range compose.Services {
		for _, v := range service.Volumes {
			mount, _ := v.(string)
			file, ok := strings.CutPrefix(mount, "./monitoring/")
			if !ok {
				continue
			}
			mounts++
			file, _, _ = strings.Cut(file, ":")
			if !listed[name+" "+file] {
				t.Errorf("monitoring/reload.sh does not start %s again when monitoring/%s changes", name, file)
			}
		}
	}
	if mounts == 0 {
		t.Fatal("no mount of ./monitoring found in docker-compose.yml")
	}
}

// A command without docker-compose.ha.yml must not turn a standby into a server
// that drives the plant: the role comes from the base file too.
func TestTheRoleInAPairDoesNotDependOnTheOverlay(t *testing.T) {
	root := repoRoot(t)
	type file struct {
		Services map[string]struct {
			Environment map[string]any `yaml:"environment"`
		} `yaml:"services"`
	}
	var base, ha file
	if err := yaml.Unmarshal([]byte(read(t, root, "docker-compose.yml")), &base); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte(read(t, root, "docker-compose.ha.yml")), &ha); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for name, service := range ha.Services {
		for key := range service.Environment {
			if !strings.HasPrefix(key, "OPENEDGE_") {
				continue
			}
			checked++
			if _, ok := base.Services[name].Environment[key]; !ok {
				t.Errorf("%s of %s is only in docker-compose.ha.yml", key, name)
			}
		}
	}
	if checked == 0 {
		t.Fatal("docker-compose.ha.yml sets no OPENEDGE_ variable")
	}
}
