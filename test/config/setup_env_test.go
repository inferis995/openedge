package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scripts/setup-env.sh runs at every start and every update: it makes what is
// missing and leaves what is there. Neither template of this public repository
// may leave one of its values in an installation.
func TestSetupEnvMakesTheSecretsOnce(t *testing.T) {
	for _, example := range []string{".env.example", ".env.cloud.example"} {
		t.Run(example, func(t *testing.T) {
			dir := t.TempDir()
			raw, err := os.ReadFile(filepath.Join(repoRoot(t), example))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, example), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			first, second := setupEnv(t, dir, example), setupEnv(t, dir, example)
			for _, key := range []string{"JWT_SECRET", "POSTGRES_PASSWORD", "MQTT_ADMIN_PASSWORD", "REDIS_PASSWORD",
				"GRAFANA_ADMIN_PASSWORD", "ENCRYPTION_KEY", "OPENEDGE_INITIAL_ADMIN_PASSWORD"} {
				if len(first[key]) < 16 || strings.Contains(first[key], "CHANGE_ME") {
					t.Errorf("%s was not made: %q", key, first[key])
				}
				if first[key] != second[key] {
					t.Errorf("%s changes at every start", key)
				}
			}
			if n := len(first["ENCRYPTION_KEY"]); n != 32 {
				t.Errorf("ENCRYPTION_KEY has %d characters: core-api takes 32 and nothing else", n)
			}
		})
	}
}

// A database or a broker already there may be using the default of a password
// that .env does not mention: it is not made up.
func TestSetupEnvKeepsWhatIsInUse(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("JWT_SECRET=mine\nREDIS_PASSWORD=\nNOTE=a b $c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := setupEnv(t, dir, ".env.example")
	for _, key := range []string{"POSTGRES_PASSWORD", "MQTT_ADMIN_PASSWORD"} {
		if v, there := env[key]; there {
			t.Errorf("%s was missing and is now %q", key, v)
		}
	}
	if env["JWT_SECRET"] != "mine" || env["NOTE"] != "a b $c" {
		t.Errorf("what was set has changed: %v", env)
	}
	if env["REDIS_PASSWORD"] == "" {
		t.Error("Redis is still without a password")
	}
}

func setupEnv(t *testing.T, dir, example string) map[string]string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", filepath.Join(repoRoot(t), "scripts", "setup-env.sh"), example)
	cmd.Env = append(os.Environ(), "OE_ROOT="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("setup-env.sh: %v\n%s", err, out)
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
