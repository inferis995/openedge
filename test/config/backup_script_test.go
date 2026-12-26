package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A docker with the answers scripts/backup.sh needs. The first session that
// locks the tables finds one made meanwhile, and ends a while after it is told
// to; the second one is good.
const fakeDocker = `#!/bin/bash
case "$*" in
  info*) ;;
  ps*) echo 0123456789abcdef ;;
  *printenv\ POSTGRES_USER) echo u ;;
  *printenv\ POSTGRES_DB) echo d ;;
  *pg_isready*) ;;
  *pg_dump*) case "$*" in *--snapshot=good*) ;; *) exit 1 ;; esac
    head -c 4096 /dev/urandom | base64; echo '-- PostgreSQL database dump complete' ;;
  *pg_database_size*) echo 1000000 ;;
  *pg_database*) echo 1 ;;
  "exec -i"*)
    while read -r line; do case "$line" in *pg_export_snapshot*) break ;; esac; done
    if mkdir "$FAKE_STATE/first" 2>/dev/null; then
      echo 'snapshot early again'; cat > /dev/null; sleep 0.5
    else
      sleep 1; echo 'snapshot good'; cat > /dev/null
    fi ;;
esac
`

// The backup starts over when a table is made while it locks them, and what is
// left of the first attempt does not end the second.
func TestTheBackupStartsOverWhenATableIsMade(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	bin, out := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeDocker), 0o700); err != nil { //nolint:gosec // a program: it must be executable
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "bash", "../../scripts/backup.sh", "--plain", "--no-rotate", "--output", out)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "FAKE_STATE="+bin)
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, strings.ReplaceAll(string(raw), "\x00", "\\0"))
	}
	if files, _ := filepath.Glob(filepath.Join(out, "openedge_d_*.sql.gz")); len(files) != 1 {
		t.Fatalf("backups written: %v", files)
	}
}
