//go:build linux

package modbus

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/ralph/industrial-edge-middleware/internal/modbus/modbussim"
)

// A serial port that is one for the operating system too: the two ends of a
// pseudo terminal, the simulator on the other one.
func TestSerialPort(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Skipf("no pseudo terminals here: %v", err)
	}
	if err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	u := modbussim.NewUnit(200)
	u.Holding[0], u.Holding[124] = 21, 42
	l := modbussim.New(u)
	l.Frames, l.Complain = true, t.Errorf
	done := make(chan struct{})
	go func() { l.Serve(master); close(done) }()

	cfg, err := ParseConfig(map[string]interface{}{"transport": "rtu", "device": fmt.Sprintf("/dev/pts/%d", n), "baud_rate": 115200, "timeout_ms": 300})
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(&cfg)
	p := c.NewPlan(ints(t, "40001", "40125", "2/40001"))
	for i := 0; i < 3; i++ {
		if got := values(t, c, p); !reflect.DeepEqual(got, []string{"21", "42", "silent"}) {
			t.Errorf("%q", got)
		}
	}
	if err := c.Write(t.Context(), item(t, "40002", "REAL"), 3.5); err != nil {
		t.Error(err)
	}
	if v, err := c.ReadItem(t.Context(), item(t, "40002", "REAL")); err != nil || v != float32(3.5) {
		t.Errorf("%v, %v", v, err)
	}

	// The adapter is pulled out of its socket.
	l.Drop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the simulator does not stop")
	}
	if err := readErr(t, c, p); !lost(err) {
		t.Errorf("without the port: %v", err)
	}
	c.Close()
}
