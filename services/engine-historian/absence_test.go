package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWhenTheBrokerWasNotThere(t *testing.T) {
	day := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	at := func(minutes float64) time.Time { return day.Add(time.Duration(minutes * float64(time.Minute))) }
	uptime := func(p *presence, now time.Time, up time.Duration) {
		p.said([]byte(fmt.Sprintf("%d seconds", int(up.Seconds()))), now)
	}
	for _, c := range []struct {
		name string
		seen time.Time     // by the process before, or by this one
		back time.Time     // when it is connected (again)
		up   time.Duration // what the broker says then, -1 for nothing
		want string
	}{
		{"the server was off for an hour", at(0), at(60), 30 * time.Second, "10:00:00-10:59:30"},
		{"only this program was", at(0), at(60), 90 * time.Minute, ""},
		{"the programs were started again", at(0), at(0.9), 5 * time.Second, ""},
		{"the first start of all", time.Time{}, at(60), 30 * time.Second, ""},
		{"a broker that does not say it", at(0), at(60), -1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := presence{seen: c.seen}
			uptime(&p, c.seen, 24*time.Hour) // of the connection before: it says nothing of this one
			p.step(c.back.Add(-time.Second), false)
			got := ""
			for s := range 90 {
				now := c.back.Add(time.Duration(s) * time.Second)
				if s == 2 && c.up >= 0 {
					uptime(&p, now, c.up+2*time.Second)
				}
				from, to, away := p.step(now, true)
				if away {
					got = from.Format("15:04:05") + "-" + to.Format("15:04:05")
					p.settled()
				}
			}
			if got != c.want {
				t.Errorf("away %q, wanted %q", got, c.want)
			}
			if !p.before.IsZero() {
				t.Error("it is not settled after a minute and a half")
			}
		})
	}
}

// What the next process reads is the last time the broker was seen, and not
// while an absence is still to be marked: off again, it would be forgotten.
func TestTheBrokerSeenOnDisk(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	read := func() string {
		var p presence
		p.load(dir)
		if p.seen.IsZero() {
			return "never"
		}
		return p.seen.Sub(now).String()
	}
	var p presence
	p.load(dir)
	p.step(now, true)
	p.save(now, false)
	if got := read(); got != "0s" {
		t.Fatalf("seen %s", got)
	}
	p.step(now.Add(3*time.Second), true)
	p.save(now.Add(3*time.Second), false)
	if got := read(); got != "0s" {
		t.Errorf("written again after three seconds: %s", got)
	}
	p.step(now.Add(4*time.Second), false)
	p.step(now.Add(time.Hour), true)
	p.save(now.Add(time.Hour), true)
	if got := read(); got != "0s" {
		t.Errorf("with an absence to mark: %s", got)
	}
	p.settled()
	p.save(now.Add(time.Hour), true)
	if got := read(); got != "1h0m0s" {
		t.Errorf("once it is marked: %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, seenFile), []byte("\x00\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "never" {
		t.Errorf("a file cut short: %s", got)
	}
}

// A power cut from the 100th second to the 1000th: every value ends there,
// after what was stored in the last moments, and is taken up again with its
// gateway; a reading that came meanwhile, or that a gateway had kept, stays.
func TestTheServerWasOff(t *testing.T) {
	p := newPlant(t)
	p.value(1, "level", 5, 0, 0).value(1, "level", 6, 103, 0).value(2, "lab", 7, 0, 0).value(3, "count", 9, 0, 0).settled()
	p.setLive(2, 7, 0)
	p.d.Exec(`INSERT INTO system_events (time, gateway_id, status, message) VALUES ($1, 1, 'online', '')`, p.at(0))
	p.again() // no matter how it was stopped
	p.value(3, "count", 9, 1010, 0).settled()
	p.say("sys/health/1/1", []byte("online"), true).settled()
	heard, _ := p.s.links.get(linkKey{1, 1})

	for range 2 { // it can be asked twice: the first time half of it may have worked
		if err := p.s.wasOff(p.at(100), p.at(1000)); err != nil {
			t.Fatal(err)
		}
	}
	p.rows("the last value is of just after the broker was last seen", 1, "0:5(0,mqtt) 103:6(0,mqtt) 103.001:-(2,offline)")
	p.rows("read once a day", 2, "0:7(0,mqtt) 100:-(2,offline)")
	p.rows("read since", 3, "0:9(0,mqtt) 100:-(2,offline) 1010:9(0,mqtt)")
	if got := p.live(2); got != "7 2 comm_failure" {
		t.Errorf("the live value of a tag not read since: %s", got)
	}
	var events string
	if err := p.d.QueryRowContext(context.Background(), `SELECT string_agg(status, ' ' ORDER BY time) FROM system_events`).Scan(&events); err != nil || events != "online offline online" {
		t.Errorf("the events are %q (%v)", events, err)
	}

	since, ok := p.s.links.backSince(linkKey{1, 1}, p.at(1000).UnixMilli())
	if !ok || since != heard.since {
		t.Fatalf("the gateway is back since %d (%v), it said so at %d", since, ok, heard.since)
	}
	rows, err := p.s.resumeValues(linkKey{1, 1}, p.at(1015))
	if err != nil {
		t.Fatal(err)
	}
	p.s.addAll(rows)
	p.rows("taken up again", 2, "0:7(0,mqtt) 100:-(2,offline) 1015:7(1,held)")
	p.rows("not what was read since", 3, "0:9(0,mqtt) 100:-(2,offline) 1010:9(0,mqtt)")

	// What a gateway had kept fills the gap.
	p.value(1, "level", 6, 500, 0).settled()
	p.rows("from the gateway's memory", 1, "0:5(0,mqtt) 103:6(0,mqtt) 103.001:-(2,offline) 500:6(0,mqtt) 1015:6(1,held)")
}

// A program that publishes its values itself never says how it is, and its
// values are not left waiting for that.
func TestWhichGatewaysNeverSpeak(t *testing.T) {
	p := newPlant(t)
	silent := func() string {
		t.Helper()
		all, silent, err := p.s.allGateways(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, k := range all {
			out += fmt.Sprintf("%d/%d:%t ", k.org, k.gateway, silent[k])
		}
		return out
	}
	if got := silent(); got != "1/1:true 2/2:true " {
		t.Errorf("before anything was heard: %s", got)
	}
	p.say("sys/health/1/1", []byte("online"), false).settled()
	if got := silent(); got != "1/1:false 2/2:true " {
		t.Errorf("one has spoken: %s", got)
	}
	p.again()
	if got := silent(); got != "1/1:false 2/2:true " {
		t.Errorf("it had, to the process before: %s", got)
	}
}

// A gateway that has said nothing since is news when it does.
func TestAGatewayNotHeardOfSince(t *testing.T) {
	var l links
	k := linkKey{1, 1}
	l.set(k, "online", 1000)
	l.set(k, "online", 5000)
	if since, ok := l.backSince(k, 3000); !ok || since != 5000 {
		t.Errorf("up before and after: since %d (%v)", since, ok)
	}
	if _, ok := l.backSince(k, 9000); ok {
		t.Error("nothing was heard of it")
	}
	if _, ok := l.get(k); ok {
		t.Error("its next message would be nothing new")
	}
	l.set(k, "offline", 9500)
	if _, ok := l.backSince(k, 9000); ok {
		t.Error("it is not up")
	}
	if len(l.down()) != 1 {
		t.Error("one that is down is still known to be")
	}
}
