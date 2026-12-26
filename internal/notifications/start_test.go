package notifications

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// A relay that takes the message and closes without saying goodbye has the
// message: sending it again would be a second alarm.
func TestARelayThatHangsUpAfterTakingTheMessage(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	taken := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		in := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 relay")
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			switch verb, _, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(line)), " "); verb {
			case "DATA":
				say("354 go on")
				body := ""
				for {
					l, err := in.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					body += l
				}
				taken <- body
				say("250 taken")
			case "QUIT":
				return
			default:
				say("250 ok")
			}
		}
	}()
	c := &emailChannel{host: "127.0.0.1", port: l.Addr().(*net.TCPAddr).Port, from: "openedge@plant.example", to: []string{"shift@plant.example"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Send(ctx, &Event{Severity: "critical", Status: "ACTIVE", TagAlias: "oven", Description: "hot"}); err != nil {
		t.Errorf("the relay took it: %v", err)
	}
	if subject, body := readMail(t, <-taken); !strings.Contains(body, "hot") || subject != "[OpenEdge][CRITICAL] ACTIVE — oven" {
		t.Errorf("taken: %q, %q", subject, body)
	}
}

// Until the settings have been read nobody knows which channels there are:
// what was queued before the restart stays, and what happens now waits.
func TestNothingIsLostWhileTheSettingsCannotBeRead(t *testing.T) {
	conn := testDB(t)
	if _, err := dispatcher(conn).persist(&Event{AlarmID: 1, DefinitionID: 1, OrgID: 1, Severity: "critical", Status: "ACTIVE"}, []string{"slack"}, 0, 0); err != nil {
		t.Fatal(err)
	}

	d := dispatcher(conn)
	d.unread = true
	d.kick("slack")
	d.Dispatch(Event{AlarmID: 2, DefinitionID: 2, OrgID: 1, Severity: "critical", Status: "ACTIVE"})
	err := d.Escalate(context.Background(), &Event{AlarmID: 3, DefinitionID: 3, OrgID: 1, Severity: "critical", Status: "ACTIVE", Channels: []string{"Slack"}})
	if err == nil || !strings.Contains(err.Error(), "tried again") {
		t.Errorf("escalation: %v", err)
	}
	if errs := d.TestSend(context.Background()); len(errs) != 1 {
		t.Errorf("a test with unknown settings: %v", errs)
	}
	time.Sleep(300 * time.Millisecond)
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM notification_outbox WHERE status = 'pending'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d notifications waiting, not 2, the old one and the escalation (%v)", n, err)
	}

	slack := &fakeChannel{name: "slack"}
	if _, err := conn.ExecContext(t.Context(), `UPDATE notification_outbox SET next_attempt_at = NOW()`); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.channels, d.unread = []Channel{slack}, false // as reload does when it can read them
	early := len(d.early)
	d.mu.Unlock()
	if early != 1 {
		t.Errorf("%d events kept for later, not 1", early)
	}
	d.kick("slack")
	eventually(t, "the waiting ones arrive", func() bool { return len(slack.events()) == 2 })
	d.reload()
	if d.unread || d.early != nil {
		t.Error("the settings can be read and it still waits")
	}
}

// One organization's storm on a dead channel does not take the others' place.
func TestAnOrganizationsStormLeavesRoomForTheOthers(t *testing.T) {
	conn := testDB(t)
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO notification_outbox (org_id, channel, subject_key, critical, event, attempts, next_attempt_at)
		SELECT 1, 'slack', i::text, false, '{}', 1, NOW() + INTERVAL '1 hour' FROM generate_series(1, $1) i`, maxPending); err != nil {
		t.Fatal(err)
	}
	d := dispatcher(conn)
	for org, want := range map[int]bool{1: false, 2: true} {
		kept, err := d.persist(&Event{AlarmID: 5, OrgID: org, Severity: "warning", Status: "ACTIVE"}, []string{"slack"}, 0, time.Hour)
		if err != nil || kept["slack"] != want {
			t.Errorf("organization %d: kept %v (%v), want %v", org, kept["slack"], err, want)
		}
	}
}
