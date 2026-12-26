// Package snmptest runs the agent that the tests talk with:
// test/acceptance/snmpsim.py, which is pysnmp, an implementation of SNMP that is
// not ours. OPENEDGE_BACNET_PYTHON names a Python that has it.
package snmptest

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Agent is the network card of a UPS. It answers to the communities public
// (reads) and private (writes too), and to the v3 users of User and ReadOnly.
type Agent struct {
	t       testing.TB
	Port    int
	control int
	temp    string
	cmd     *exec.Cmd
}

// start runs the simulator as the SNMP engine named by the first argument, with
// a counter of 64 bits too.
const start = `
import asyncio, importlib.util, sys
from pysnmp.entity import engine
from pysnmp.proto.rfc1902 import OctetString
make, name = engine.SnmpEngine, sys.argv[1]
engine.SnmpEngine = lambda: make(snmpEngineID=OctetString(hexValue=name))
sys.argv = sys.argv[2:]
spec = importlib.util.spec_from_file_location("snmpsim", sys.argv[0])
sim = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sim)
sim.OBJECTS["1.3.6.1.2.1.31.1.1.1.6.1"] = (sim.v2c.Counter64(9007199254740993), False)
asyncio.run(sim.main())
`

// EngineID is the engine an agent is at first.
const EngineID = "80004fb8054f70656e555053"

// Start runs an agent until the test ends. The test is skipped without pysnmp.
func Start(t testing.TB) *Agent {
	t.Helper()
	a := &Agent{t: t, Port: FreePort(t), control: freeTCP(t), temp: t.TempDir()}
	a.Run(EngineID)
	t.Cleanup(a.Stop)
	return a
}

func python(t testing.TB) string {
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" || exec.CommandContext(t.Context(), py, "-c", "import pysnmp").Run() != nil { //nolint:gosec // the Python of the tests
		t.Skip("OPENEDGE_BACNET_PYTHON does not name a Python with pysnmp")
	}
	return py
}

// Run starts the agent again after Stop. An engine that keeps its name counts
// how many times it was started (engineBoots).
func (a *Agent) Run(engineID string) {
	a.t.Helper()
	_, here, _, _ := runtime.Caller(0)
	script := filepath.Join(filepath.Dir(here), "..", "..", "..", "test", "acceptance", "snmpsim.py")
	a.cmd = exec.Command(python(a.t), "-I", "-c", start, engineID, script, "--address", fmt.Sprintf("127.0.0.1:%d", a.Port), //nolint:gosec,noctx // stopped by Stop
		"--control", fmt.Sprint(a.control))
	a.cmd.Env = append(os.Environ(), "TMPDIR="+a.temp) // where the boots are counted
	a.cmd.Stderr = os.Stderr
	if err := a.cmd.Start(); err != nil {
		a.t.Fatal(err)
	}
	for range 150 {
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", a.control), time.Second); err == nil { //nolint:noctx // a test
			_ = c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	a.t.Fatal("the agent did not start")
}

// Stop ends the agent: it answers no more.
func (a *Agent) Stop() {
	if a.cmd != nil {
		_ = a.cmd.Process.Kill()
		_ = a.cmd.Wait()
		a.cmd = nil
	}
}

// Connection is the connection_config of the agent, with more settings.
func (a *Agent) Connection(more ...map[string]interface{}) map[string]interface{} {
	c := map[string]interface{}{"host": "127.0.0.1", "port": float64(a.Port), "timeout_ms": float64(500)}
	for _, m := range more {
		for k, v := range m {
			c[k] = v
		}
	}
	return c
}

// User is the v3 user that reads and writes, ReadOnly one that reads.
func User() map[string]interface{} {
	return map[string]interface{}{"version": "3", "username": "ops", //nolint:gosec // of the simulator
		"auth_protocol": "SHA256", "auth_passphrase": "ops-auth-2026",
		"priv_protocol": "AES", "priv_passphrase": "ops-priv-2026"}
}

// ReadOnly is the settings of the user that only reads.
func ReadOnly() map[string]interface{} {
	return map[string]interface{}{"version": "3", "username": "opsmd5", //nolint:gosec // of the simulator
		"auth_protocol": "MD5", "auth_passphrase": "md5-auth-2026"}
}

func (a *Agent) ask(path string) map[string]interface{} {
	a.t.Helper()
	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", a.control, path)) //nolint:noctx // a test
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]interface{}
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK {
		a.t.Fatalf("%s: %s (%v)", path, body, err)
	}
	return out
}

// Set changes an object, as if the device had.
func (a *Agent) Set(oid string, value interface{}) {
	a.t.Helper()
	a.ask(fmt.Sprintf("/set?oid=%s&value=%v", oid, value))
}

// Trap sends one of the simulator's traps ("kind=linkdown&version=1") to a port
// here, and says whether an inform was confirmed.
func (a *Agent) Trap(port int, query string) bool {
	a.t.Helper()
	confirmed, _ := a.ask(fmt.Sprintf("/trap?%s&target=127.0.0.1:%d", query, port))["answered"].(bool)
	return confirmed
}

// notify sends a linkDown of port 7 as the v3 user of User.
const notify = `
import asyncio, sys
from pysnmp.hlapi.v3arch.asyncio import *
from pysnmp.proto.rfc1902 import Integer32, ObjectIdentifier
async def main():
    user = UsmUserData("ops", sys.argv[3], "ops-priv-2026", authProtocol=usmHMAC192SHA256AuthProtocol, privProtocol=usmAesCfb128Protocol)
    target = await UdpTransportTarget.create(("127.0.0.1", int(sys.argv[1])), timeout=2, retries=0)
    error, *_ = await send_notification(SnmpEngine(), user, target, ContextData(), sys.argv[2],
        ObjectType(ObjectIdentity("1.3.6.1.6.3.1.1.4.1.0"), ObjectIdentifier("1.3.6.1.6.3.1.1.5.3")),
        ObjectType(ObjectIdentity("1.3.6.1.2.1.2.2.1.1.7"), Integer32(7)))
    sys.exit(str(error) if error else 0)
asyncio.run(main())
`

// Notify sends a v3 "trap" or "inform": a linkDown of port 7. The error is of an
// inform that was not confirmed.
func Notify(t testing.TB, port int, kind, authPassphrase string) error {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), python(t), "-I", "-c", notify, fmt.Sprint(port), kind, authPassphrase).CombinedOutput() //nolint:gosec // a test
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

// FreePort is a UDP port nobody uses.
func FreePort(t testing.TB) int {
	t.Helper()
	c, err := net.ListenPacket("udp4", "127.0.0.1:0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func freeTCP(t testing.TB) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}
