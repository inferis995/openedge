// Package config checks the deployment configuration this repository ships.
//
// These are static checks — no database, no containers, no network — so they
// belong in the ordinary test run rather than in the acceptance suite. Every
// defect they cover was found late precisely because the only test that looked
// at an env template lived behind the e2e build tag and ran ten minutes after
// the change.
package config

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// repoRoot walks up from this package to the repository root.
func repoRoot(t *testing.T) string {
	t.Helper()
	if r := os.Getenv("E2E_REPO_ROOT"); r != "" {
		return r
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("cwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

// EVERY env template, not just the one that was broken first.
//
// .env.example was fixed for exactly this — an unquoted cron expression aborts
// backup.sh — and .env.cloud.example, which is what a VPS install copies, kept
// the same line unquoted for as long as the test only looked at one file. A
// test narrower than the defect class it describes is how the same bug ships
// twice.
func TestEnvTemplatesAreValidShell(t *testing.T) {
	root := repoRoot(t)

	templates, err := filepath.Glob(filepath.Join(root, ".env*.example"))
	if err != nil {
		t.Fatalf("globbing env templates: %v", err)
	}
	if len(templates) < 2 {
		t.Fatalf("expected at least .env.example and .env.cloud.example, found %v", templates)
	}

	for _, envFile := range templates {
		name := filepath.Base(envFile)
		out, err := exec.Command("sh", "-c",
			fmt.Sprintf("set -a; . %q; set +a", envFile)).CombinedOutput()
		if err != nil {
			t.Errorf("%s cannot be sourced by a shell: %v\n%s\n"+
				"scripts/backup.sh sources it under set -e, so this aborts the backup "+
				"before it dumps anything. Quote any value containing spaces.",
				name, err, out)
			continue
		}
		if len(out) > 0 {
			t.Errorf("%s produced output when sourced, which means the shell "+
				"tried to execute part of it:\n%s", name, out)
		}
	}
}

// A template that omits a secret is worse than one with a placeholder: the
// placeholder gets caught, the omission gets a default. ENCRYPTION_KEY defaults
// to empty, and core-api then stores every tenant's broker password in
// cleartext behind a single log line.
func TestCloudTemplateDeclaresEverySecret(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".env.cloud.example"))
	if err != nil {
		t.Fatalf("reading .env.cloud.example: %v", err)
	}
	body := string(raw)

	for _, key := range []string{
		"JWT_SECRET", "POSTGRES_PASSWORD", "MQTT_ADMIN_PASSWORD", "ENCRYPTION_KEY",
		"GRAFANA_ADMIN_PASSWORD", "OPENEDGE_INITIAL_ADMIN_PASSWORD",
		"PUBLIC_HOST", "ACME_EMAIL",
	} {
		if !strings.Contains(body, "\n"+key+"=") {
			t.Errorf("%s is not declared in .env.cloud.example — a VPS install would "+
				"take whatever the compose file defaults it to", key)
		}
	}
}

// The gate itself. It has one job: refuse a configuration that would come up
// insecure, and let a real one through.
func TestPreflightRefusesThePlaceholderTemplate(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "preflight.sh")

	out, err := exec.Command("bash", script, filepath.Join(root, ".env.cloud.example")).CombinedOutput()
	if err == nil {
		t.Fatalf("preflight accepted the unfilled template:\n%s", out)
	}
	// It has to name what is wrong, not merely refuse.
	for _, want := range []string{"ENCRYPTION_KEY", "PUBLIC_HOST"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("preflight did not mention %s:\n%s", want, out)
		}
	}
}

func TestPreflightAcceptsAFilledConfiguration(t *testing.T) {
	root := repoRoot(t)

	filled := strings.Join([]string{
		"PUBLIC_HOST=app.example.com",
		"ACME_EMAIL=ops@example.com",
		"ALLOWED_ORIGINS=https://app.example.com",
		"JWT_SECRET=" + strings.Repeat("a", 64),
		"POSTGRES_PASSWORD=" + strings.Repeat("b", 32),
		"MQTT_ADMIN_PASSWORD=" + strings.Repeat("c", 32),
		"ENCRYPTION_KEY=" + strings.Repeat("d", 32),
		"GRAFANA_ADMIN_PASSWORD=" + strings.Repeat("e", 24),
		"OPENEDGE_INITIAL_ADMIN_PASSWORD=" + strings.Repeat("f", 20),
		"SWAGGER_ENABLED=false",
		`BACKUP_SCHEDULE="0 3 * * *"`,
		"",
	}, "\n")

	path := filepath.Join(t.TempDir(), "prod.env")
	if err := os.WriteFile(path, []byte(filled), 0o600); err != nil {
		t.Fatalf("writing env: %v", err)
	}

	out, err := exec.Command("bash", filepath.Join(root, "scripts", "preflight.sh"), path).CombinedOutput()
	if err != nil {
		t.Fatalf("preflight refused a correctly filled configuration:\n%s", out)
	}
}

// The template's own way of writing it, which is the way an operator will
// leave it.
//
// .env.cloud.example ships ALLOWED_ORIGINS=https://${PUBLIC_HOST}, so filling
// the file in as instructed means setting PUBLIC_HOST and touching that line
// not at all. Compose expands the reference; preflight compared the raw text,
// so it failed on exactly the configuration it is meant to pass — and since
// `make vps-up` runs preflight before it starts anything, a correct cloud
// deployment was refused with a message saying CORS was broken when it was not.
//
// The test above missed it by writing the host out in full: the only shape
// nobody actually deploys.
func TestPreflightAcceptsTheTemplatesOwnVariableReference(t *testing.T) {
	root := repoRoot(t)

	filled := strings.Join([]string{
		"PUBLIC_HOST=app.example.com",
		"ACME_EMAIL=ops@example.com",
		"ALLOWED_ORIGINS=https://${PUBLIC_HOST}",
		"MQTT_PUBLIC_HOST=${PUBLIC_HOST}",
		"JWT_SECRET=" + strings.Repeat("a", 64),
		"POSTGRES_PASSWORD=" + strings.Repeat("b", 32),
		"MQTT_ADMIN_PASSWORD=" + strings.Repeat("c", 32),
		"ENCRYPTION_KEY=" + strings.Repeat("d", 32),
		"OPENEDGE_INITIAL_ADMIN_PASSWORD=" + strings.Repeat("f", 20),
		"SWAGGER_ENABLED=false",
		`BACKUP_SCHEDULE="0 3 * * *"`,
		"",
	}, "\n")

	path := filepath.Join(t.TempDir(), "prod.env")
	if err := os.WriteFile(path, []byte(filled), 0o600); err != nil {
		t.Fatalf("writing env: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "bash",
		filepath.Join(root, "scripts", "preflight.sh"), path).CombinedOutput()
	if err != nil {
		t.Fatalf("preflight refused the template's own ALLOWED_ORIGINS with PUBLIC_HOST set:\n%s", out)
	}
}

// Each class on its own, so a future change cannot quietly drop one check while
// the others keep the test green.
func TestPreflightCatchesEachDefectClass(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "preflight.sh")

	base := map[string]string{
		"PUBLIC_HOST": "app.example.com", "ACME_EMAIL": "ops@example.com",
		"ALLOWED_ORIGINS": "https://app.example.com",
		"JWT_SECRET":      strings.Repeat("a", 64), "POSTGRES_PASSWORD": strings.Repeat("b", 32),
		"MQTT_ADMIN_PASSWORD": strings.Repeat("c", 32), "ENCRYPTION_KEY": strings.Repeat("d", 32),
		"GRAFANA_ADMIN_PASSWORD": strings.Repeat("e", 24),
		"OPENEDGE_INITIAL_ADMIN_PASSWORD": strings.Repeat("f", 20),
		"SWAGGER_ENABLED": "false", "BACKUP_SCHEDULE": `"0 3 * * *"`,
	}

	cases := []struct {
		name       string
		key, value string
		wantIn     string
	}{
		{"an encryption key of the wrong length", "ENCRYPTION_KEY", strings.Repeat("d", 16), "EXACTLY 32"},
		{"a short JWT secret", "JWT_SECRET", strings.Repeat("a", 20), "at least 32"},
		{"an unquoted cron expression", "BACKUP_SCHEDULE", "0 3 * * *", "BACKUP_SCHEDULE"},
		{"the example domain", "PUBLIC_HOST", "app.yourcompany.com", "PUBLIC_HOST"},
		{"a placeholder secret", "JWT_SECRET", "CHANGE_ME_GENERATE", "JWT_SECRET"},
		{"a short admin password", "OPENEDGE_INITIAL_ADMIN_PASSWORD", "short", "global"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			for k, v := range base {
				if k == tc.key {
					continue
				}
				fmt.Fprintf(&b, "%s=%s\n", k, v)
			}
			fmt.Fprintf(&b, "%s=%s\n", tc.key, tc.value)

			path := filepath.Join(t.TempDir(), "broken.env")
			if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
				t.Fatalf("writing env: %v", err)
			}

			out, err := exec.Command("bash", script, path).CombinedOutput()
			if err == nil {
				t.Fatalf("preflight accepted %s:\n%s", tc.name, out)
			}
			if !strings.Contains(string(out), tc.wantIn) {
				t.Fatalf("the refusal does not explain %s (expected %q):\n%s", tc.name, tc.wantIn, out)
			}
		})
	}
}

// Grafana runs only with the monitoring profile, which is off by default.
// Demanding its password from every deployment would be a check that cries
// wolf — and those get ignored, including on the deployment where it matters.
func TestPreflightAsksForTheGrafanaPasswordOnlyWithMonitoring(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "preflight.sh")

	env := strings.Join([]string{
		"PUBLIC_HOST=app.example.com", "ACME_EMAIL=ops@example.com",
		"ALLOWED_ORIGINS=https://app.example.com",
		"JWT_SECRET=" + strings.Repeat("a", 64),
		"POSTGRES_PASSWORD=" + strings.Repeat("b", 32),
		"MQTT_ADMIN_PASSWORD=" + strings.Repeat("c", 32),
		"ENCRYPTION_KEY=" + strings.Repeat("d", 32),
		"OPENEDGE_INITIAL_ADMIN_PASSWORD=" + strings.Repeat("f", 20),
		"GRAFANA_ADMIN_PASSWORD=CHANGE_ME_STRONG",
		"SWAGGER_ENABLED=false", `BACKUP_SCHEDULE="0 3 * * *"`, "",
	}, "\n")

	path := filepath.Join(t.TempDir(), "prod.env")
	if err := os.WriteFile(path, []byte(env), 0o600); err != nil {
		t.Fatalf("writing env: %v", err)
	}

	// Monitoring off: the placeholder is harmless, and must not block a deploy.
	out, err := exec.Command("bash", script, path).CombinedOutput()
	if err != nil {
		t.Fatalf("preflight blocked a deployment over a Grafana that will not run:\n%s", out)
	}
	// It should still say something, so turning monitoring on later is not a surprise.
	if !strings.Contains(string(out), "GRAFANA_ADMIN_PASSWORD") {
		t.Errorf("no warning about the placeholder at all:\n%s", out)
	}

	// Monitoring on: the same value now publishes a Grafana whose password is
	// in a public repository.
	out, err = exec.Command("bash", script, path, "--with-monitoring").CombinedOutput()
	if err == nil {
		t.Fatalf("preflight --with-monitoring accepted the placeholder Grafana password:\n%s", out)
	}
}

// A server on a plant's network has no public name, no Let's Encrypt and no
// Traefik. Held to the rules of a public one, preflight refused every on-prem
// installation, and the go-live checklist asks to run it.
func TestPreflightKnowsAnOnPremServerFromACloudOne(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "preflight.sh")

	env := strings.Join([]string{
		"JWT_SECRET=" + strings.Repeat("a", 64),
		"POSTGRES_PASSWORD=" + strings.Repeat("b", 32),
		"MQTT_ADMIN_PASSWORD=" + strings.Repeat("c", 32),
		"ENCRYPTION_KEY=" + strings.Repeat("d", 32),
		"OPENEDGE_INITIAL_ADMIN_PASSWORD=" + strings.Repeat("f", 20),
		`BACKUP_SCHEDULE="0 3 * * *"`, "",
	}, "\n")
	path := filepath.Join(t.TempDir(), "onprem.env")
	if err := os.WriteFile(path, []byte(env), 0o600); err != nil {
		t.Fatalf("writing env: %v", err)
	}

	if out, err := exec.CommandContext(t.Context(), "bash", script, path).CombinedOutput(); err != nil {
		t.Fatalf("preflight refused an on-prem server for what only a public one needs:\n%s", out)
	}
	out, err := exec.CommandContext(t.Context(), "bash", script, path, "--cloud").CombinedOutput()
	if err == nil {
		t.Fatalf("preflight --cloud accepted a server without a public name:\n%s", out)
	}
	if !strings.Contains(string(out), "PUBLIC_HOST") {
		t.Errorf("the refusal does not mention PUBLIC_HOST:\n%s", out)
	}

	// The secrets are checked on both.
	if err := os.WriteFile(path, []byte(strings.Replace(env, strings.Repeat("d", 32), "short", 1)), 0o600); err != nil {
		t.Fatalf("writing env: %v", err)
	}
	if out, err := exec.CommandContext(t.Context(), "bash", script, path).CombinedOutput(); err == nil {
		t.Fatalf("preflight accepted an on-prem server with a wrong ENCRYPTION_KEY:\n%s", out)
	}
}

// `make setup-env` runs at every start and every update: it makes what is
// missing and leaves what is there.
func TestSetupEnvMakesTheSecretsOnce(t *testing.T) {
	root := repoRoot(t)
	for _, tool := range []string{"make", "openssl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not on PATH")
		}
	}
	dir := t.TempDir()
	for _, f := range []string{"Makefile", ".env.example"} {
		raw, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, f), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	setup := func() map[string]string {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), "make", "-s", "-C", dir, "setup-env").CombinedOutput(); err != nil {
			t.Fatalf("make setup-env: %v\n%s", err, out)
		}
		raw, err := os.ReadFile(filepath.Join(dir, ".env"))
		if err != nil {
			t.Fatal(err)
		}
		env := map[string]string{}
		for _, line := range strings.Split(string(raw), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
				if _, twice := env[k]; twice {
					t.Errorf("%s is there twice", k)
				}
				env[k] = v
			}
		}
		return env
	}
	first, second := setup(), setup()
	for _, key := range []string{"JWT_SECRET", "POSTGRES_PASSWORD", "MQTT_ADMIN_PASSWORD", "REDIS_PASSWORD", "GRAFANA_ADMIN_PASSWORD",
		"ENCRYPTION_KEY", "OPENEDGE_INITIAL_ADMIN_PASSWORD"} {
		if len(first[key]) < 16 || strings.Contains(first[key], "CHANGE_ME") {
			t.Errorf("%s was not made: %q", key, first[key])
		}
		if first[key] != second[key] {
			t.Errorf("%s changes at every start", key)
		}
	}
}
