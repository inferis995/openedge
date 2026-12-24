package backup

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// The scripts of the server run here as they are, against the database of the
// test. They reach it through docker: fakeDocker is as much of it as they use,
// with this machine as the container. (On a real stack: test/backup/run.sh.)
const fakeDocker = `#!/usr/bin/env bash
case $1 in
	info) ;;
	ps) case "$*" in *"$POSTGRES_CONTAINER"*) echo "$POSTGRES_CONTAINER" ;; esac ;;
	inspect) echo test-image ;;
	exec)
		shift
		while [[ $1 == -* ]]; do
			if [ "$1" = -e ]; then export "${2?}"; shift; fi
			shift
		done
		shift
		case "$*" in *"df -Pk"*)
			[ -z "${FAKE_FREE_KB:-}" ] || { printf 'x\nx 0 0 %s 0%% /\n' "$FAKE_FREE_KB"; exit; } ;;
		esac
		exec "$@" ;;
	*) echo "docker $*: not in this test" >&2; exit 1 ;;
esac
`

// script prepares a script of scripts/; what it says ends in out.
func (r *rig) script(t *testing.T, name string, args ...string) (cmd *exec.Cmd, out *bytes.Buffer) {
	t.Helper()
	for _, tool := range []string{"bash", "pg_isready", "awk", "gzip", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeDocker), 0o755); err != nil { //nolint:gosec // it is run
		t.Fatal(err)
	}
	out = &bytes.Buffer{}
	cmd = exec.CommandContext(t.Context(), "bash", append([]string{filepath.Join("..", "..", "scripts", name)}, args...)...)
	cmd.Stdout, cmd.Stderr = out, out
	c := r.e.Conn
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "OE_ROOT="+t.TempDir(), "BACKUP_DIR="+r.e.Dir,
		"POSTGRES_CONTAINER=oe-test-postgres", "POSTGRES_USER="+c.User, "POSTGRES_DB="+c.Database, "PGDATA="+t.TempDir(),
		"PGHOST="+c.Host, "PGPORT="+strconv.Itoa(c.Port), "PGPASSWORD="+c.Password)
	return cmd, out
}
