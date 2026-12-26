package mbus

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/mbus/mbussim"
)

func bus(t *testing.T, meters ...*mbussim.Meter) (*mbussim.Bus, *Client) {
	t.Helper()
	b, err := mbussim.Listen("127.0.0.1:0", meters...)
	if err != nil {
		t.Fatal(err)
	}
	b.Complain = t.Errorf
	t.Cleanup(b.Close)
	c := NewClient(&Config{Host: "127.0.0.1", Port: b.Port(), Baud: 38400, Timeout: 150 * time.Millisecond})
	t.Cleanup(c.Close)
	return b, c
}

// volume is a record: liters in 32 bits.
func volume(liters uint32) string {
	return fmt.Sprintf("0413%02X%02X%02X%02X", byte(liters), byte(liters>>8), byte(liters>>16), byte(liters>>24))
}

func values(tg *Telegram) string {
	if tg == nil {
		return "nothing"
	}
	var out []string
	for i := range tg.Records {
		out = append(out, fmt.Sprintf("%d=%v", tg.Records[i].Index, tg.Records[i].Value))
	}
	return strings.Join(out, " ")
}

func TestReadAgain(t *testing.T) {
	m := &mbussim.Meter{Primary: 5, ID: "12345678", Telegrams: []string{volume(1000), volume(2000) + volume(3000), volume(4000)}}
	b, c := bus(t, m)
	want := func(meter Meter, s string) {
		t.Helper()
		if tg, err := c.Read(t.Context(), meter); err != nil || values(tg) != s || tg.Rest != nil || tg.Header.ID != "12345678" {
			t.Errorf("%s: %s %v, want %s", meter, values(tg), err, s)
		}
	}
	number := Meter{Primary: -1, Secondary: "12345678"}
	want(Meter{Primary: 5}, "0=1 1=2 2=3 3=4")
	// A meter answers a request with the frame count bit of the one before with
	// the same telegram again: every reading must be a new one.
	for i := uint32(5); i < 8; i++ {
		b.Lock()
		m.Telegrams = []string{volume(i * 1000)}
		b.Unlock()
		want(Meter{Primary: 5}, fmt.Sprintf("0=%d", i))
		want(number, fmt.Sprintf("0=%d", i))
	}
	b.Lock()
	defer b.Unlock()
	if m.Reads != 3+2*3 || b.Connections != 1 {
		t.Errorf("%d telegrams read on %d connections", m.Reads, b.Connections)
	}
}

func TestDamagedAnswersAreAskedAgain(t *testing.T) {
	m := &mbussim.Meter{Primary: 5, ID: "12345678", Telegrams: []string{volume(1000), volume(2000)}, Damage: 1}
	b, c := bus(t, m)
	for _, meter := range []Meter{{Primary: 5}, {Primary: -1, Secondary: "12345678"}} {
		for damage := 1; damage <= 2; damage++ {
			b.Lock()
			m.Damage = damage
			b.Unlock()
			if tg, err := c.Read(t.Context(), meter); err != nil || values(tg) != "0=1 1=2" {
				t.Errorf("%s with %d damaged answers: %s %v", meter, damage, values(tg), err)
			}
		}
	}
	// Always damaged: said, and not for ever.
	b.Lock()
	m.Damage = 1000
	b.Unlock()
	if _, err := c.Read(t.Context(), Meter{Primary: 5}); !errors.Is(err, ErrGarbled) {
		t.Error(err)
	}
}

// What a slow meter says after its time is not the answer of the next one.
func TestLateAnswer(t *testing.T) {
	slow := &mbussim.Meter{Primary: 5, ID: "55555555", Telegrams: []string{volume(5000)}, Delay: 200 * time.Millisecond}
	quick := &mbussim.Meter{Primary: 6, ID: "66666666", Telegrams: []string{volume(6000)}}
	_, c := bus(t, slow, quick)
	for range 3 {
		if tg, err := c.Read(t.Context(), Meter{Primary: 5}); err == nil && values(tg) != "0=5" {
			t.Errorf("the slow meter: %s", values(tg))
		}
		if tg, err := c.Read(t.Context(), Meter{Primary: 6}); err != nil || values(tg) != "0=6" {
			t.Errorf("the quick meter: %s %v", values(tg), err)
		}
	}
}

func TestSilentMeter(t *testing.T) {
	_, c := bus(t, &mbussim.Meter{Primary: 6, ID: "66666666", Telegrams: []string{volume(6000)}})
	start := time.Now()
	for _, m := range []Meter{{Primary: 5}, {Primary: -1, Secondary: "12345678"}} {
		if _, err := c.Read(t.Context(), m); !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%s: %v", m, err)
		}
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("two silent meters held the bus for %s", took)
	}
	if tg, err := c.Read(t.Context(), Meter{Primary: 6}); err != nil || values(tg) != "0=6" {
		t.Errorf("%s %v", values(tg), err)
	}
}

func TestRefusals(t *testing.T) {
	busy := &mbussim.Meter{Primary: 5, ID: "12345678", Refuse: []byte{8}}
	empty := &mbussim.Meter{Primary: 6, ID: "66666666"}
	_, c := bus(t, busy, empty)
	for primary, want := range map[int]string{5: "busy", 6: "no data to give"} {
		if _, err := c.Read(t.Context(), Meter{Primary: primary}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("meter %d: %v, want %q", primary, err, want)
		}
	}
}

// A converter closes a connection that is idle: the next reading makes another
// one, and nobody notices.
func TestConverterHangsUp(t *testing.T) {
	b, c := bus(t, &mbussim.Meter{Primary: 5, ID: "12345678", Telegrams: []string{volume(1000)}})
	for range 3 {
		if tg, err := c.Read(t.Context(), Meter{Primary: 5}); err != nil || values(tg) != "0=1" {
			t.Errorf("%s %v", values(tg), err)
		}
		b.Hangup()
	}
	b.Close()
	if _, err := c.Read(t.Context(), Meter{Primary: 5}); !errors.As(err, new(LinkError)) {
		t.Errorf("without a converter: %v", err)
	}
}

func TestCloseEndsTheConversation(t *testing.T) {
	b, c := bus(t)
	b.Deaf = true
	done := make(chan error)
	go func() { done <- c.ScanPrimary(context.Background(), 0, MaxPrimary, func(Found) {}) }()
	time.Sleep(300 * time.Millisecond)
	c.Close()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("the scan goes on")
	}
}

func TestScan(t *testing.T) {
	data := []string{volume(1000)}
	_, c := bus(t,
		&mbussim.Meter{Primary: 1, ID: "10000001", Telegrams: data},
		&mbussim.Meter{Primary: 0, ID: "10000002", Telegrams: data},
		&mbussim.Meter{Primary: 0, ID: "10100002", Telegrams: data, Delay: 30 * time.Millisecond},
		&mbussim.Meter{Primary: 250, ID: "98765432", Telegrams: data},
		&mbussim.Meter{Primary: 0, ID: "55555555", Telegrams: data, Medium: 2},
		&mbussim.Meter{Primary: 0, ID: "55555555", Telegrams: []string{volume(123456)}, Medium: 3})
	c.cfg.Timeout = 60 * time.Millisecond
	var found []string
	note := func(f Found) {
		s := f.String()
		if f.Err != nil {
			s += "!"
		}
		found = append(found, s)
	}
	if err := c.ScanPrimary(t.Context(), 0, 10, note); err != nil {
		t.Fatal(err)
	}
	if s := strings.Join(found, " "); s != "0! 1" {
		t.Errorf("by primary address: %s", s)
	}
	found = nil
	if err := c.ScanPrimary(t.Context(), 249, MaxPrimary, note); err != nil || strings.Join(found, " ") != "250" {
		t.Errorf("the last addresses: %v %v", found, err)
	}
	found = nil
	if err := c.ScanSecondary(t.Context(), note); err != nil {
		t.Fatal(err)
	}
	sort.Strings(found)
	if s := strings.Join(found, " "); s != "10000001 10000002 10100002 55555555! 98765432" {
		t.Errorf("by number: %s", s)
	}
}
