package enip

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/danomagnum/gologix"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Two independent implementations of the controller's side: cpppo's Logix
// simulator, in Python (OPENEDGE_BACNET_PYTHON names one that has it), and the
// server of gologix.

func roundTrip(t *testing.T, c *Client, wants []want) {
	t.Helper()
	ctx := context.Background()
	items := make([]Item, len(wants))
	for i, w := range wants {
		items[i] = itemOf(t, w.address, w.dataType)
		if err := c.Write(ctx, &items[i], w.value); err != nil {
			t.Errorf("write %s: %v", w.address, err)
		}
	}
	got, err := c.Read(ctx, items)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range wants {
		if got[i].Err != nil || !models.SameValue(w.value, got[i].Value, w.dataType) {
			t.Errorf("%s: %v (%T) %v, want %v", w.address, got[i].Value, got[i].Value, got[i].Err, w.value)
		}
	}
}

func TestAgainstCpppo(t *testing.T) {
	cfg := startCpppo(t, "Speed=REAL", "Count=DINT", "Arr=DINT[10]", "Small=SINT", "Name=STRING", "Short=SSTRING",
		"Motor.Speed=REAL", "Program:Main.Counter=INT", "Status=DINT", "Big=LREAL", "Long=LINT", "Unsigned=UDINT")
	c := newClient(t, cfg)
	roundTrip(t, c, []want{
		{"Speed", "REAL", 12.5}, {"Count", "DINT", int64(-70000)}, {"Arr[3]", "DINT", int64(33)}, {"Small", "INT", int64(-5)},
		{"Name", "STRING", "Linea 1"}, {"Short", "STRING", "ok"}, {"Motor.Speed", "REAL", 1450.0}, {"Program:Main.Counter", "INT", int64(7)},
		{"Status", "DINT", int64(33)}, {"Big", "LREAL", 1e10}, {"Long", "LINT", int64(9007199254740993)}, {"Unsigned", "UDINT", int64(4000000000)},
	})
	checkRead(t, c, []want{{"Status.5", "BOOL", true}, {"Status.4", "BOOL", false}, {"Nope", "REAL", nil}, {"Arr[10]", "DINT", nil}, {"Speed", "REAL", float32(12.5)}})
	id, err := c.ReadIdentity(context.Background())
	if err != nil || id.ProductName == "" {
		t.Errorf("identity %+v %v", id, err)
	}
	checkRead(t, c, []want{{"@1/1/7", "STRING", id.ProductName}, {"@1/1/1:UINT", "UINT", uint64(id.Vendor)}})
	if tags, err := c.ListTags(context.Background()); err == nil {
		t.Errorf("a device without a list of tags: %v %v", tags, err)
	}
}

func TestAgainstGologix(t *testing.T) {
	tcp, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenPacket("udp", "127.0.0.1:0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	router := gologix.NewRouter()
	tags := &gologix.MapTagProvider{Data: map[string]any{"speed": float32(0), "count": int32(0), "word": int16(0), "small": int8(0), "long": int64(0),
		"big": float64(0), "arr": make([]int32, 300), "wide": make([]float64, 5)}}
	router.HandleTags([]byte{1, 0}, tags)
	server := gologix.NewServer(router)
	server.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	done := make(chan struct{})
	go func() { _ = server.Serve(tcp, udp); close(done) }()
	t.Cleanup(func() { _, _ = tcp.Close(), udp.Close(); <-done })
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": tcp.Addr().(*net.TCPAddr).Port})
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(t, &cfg)
	roundTrip(t, c, []want{{"Speed", "REAL", 21.7}, {"Count", "DINT", int64(-5)}, {"Word", "INT", int64(300)}, {"Small", "INT", int64(-5)},
		{"Long", "LINT", int64(9007199254740993)}, {"Big", "LREAL", 0.1}, {"Arr[299]", "DINT", int64(7)}})
	if size, _ := c.size(context.Background()); size != largeSize {
		t.Errorf("a connection of %d bytes", size)
	}
	list, err := c.ListTags(context.Background())
	if err != nil || len(list) != len(tags.Data) {
		t.Errorf("tags %+v %v", list, err)
	}
	for _, l := range list {
		if l.Name == "arr" && (l.Type != "DINT" || len(l.Dims) != 1 || l.Dims[0] != 300) {
			t.Errorf("arr is %+v", l)
		}
	}
}

// startCpppo starts cpppo's simulator with some tags.
func startCpppo(t *testing.T, tags ...string) *GatewayConfig {
	t.Helper()
	py := os.Getenv("OPENEDGE_BACNET_PYTHON")
	if py == "" || exec.CommandContext(t.Context(), py, "-c", "import cpppo").Run() != nil {
		t.Skip("no Python with cpppo in OPENEDGE_BACNET_PYTHON")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	addr := "127.0.0.1:" + strconv.Itoa(port)
	cmd := exec.Command(py, append([]string{"-I", "-m", "cpppo.server.enip", "--address", addr}, tags...)...) //nolint:gosec,noctx // stopped below
	var log strings.Builder
	cmd.Stderr = &log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	for i := 0; ; i++ {
		if conn, derr := net.DialTimeout("tcp", addr, 100*time.Millisecond); derr == nil { //nolint:noctx // a test
			_ = conn.Close()
			break
		}
		if i == 150 {
			t.Fatal("cpppo does not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	cfg, err := ParseGatewayConfig(map[string]interface{}{"host": "127.0.0.1", "port": port, "writes_enabled": true})
	if err != nil {
		t.Fatal(err)
	}
	return &cfg
}
