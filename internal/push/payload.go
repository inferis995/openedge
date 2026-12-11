package push

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Alert is an alarm event as the notification pipeline hands it over.
type Alert struct {
	AlarmID     int
	OrgID       int
	TagAlias    string
	Severity    string
	Status      string
	Value       float64
	Threshold   float64
	Description string
	OccurredAt  time.Time
	// UserIDs, when given, are the only users whose devices get it, whatever
	// their preferences: an escalation level of the alarm workflow
	// (docs/modules/ALARMS.md) chose them.
	UserIDs []int
}

// Payload is the JSON the service worker receives (public/sw: push event)
// and turns into a notification. It carries no secret and no token: only
// what the lock screen shows and where a tap leads.
type Payload struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	Tag      string `json:"tag"`
	URL      string `json:"url"`
	AlarmID  int    `json:"alarm_id,omitempty"`
	Severity string `json:"severity"`
	Status   string `json:"status"`
	TS       int64  `json:"ts"`
	Test     bool   `json:"test,omitempty"`
}

// maxPayload keeps the message within what every push service accepts
// (4096 bytes of record, less the encryption overhead and padding).
const maxPayload = 3000

// NewPayload renders an alert. The title says how serious and what; the
// body what happened; the tag makes a newer push about the same alarm
// replace the older one on the device instead of piling up.
func NewPayload(a *Alert) Payload {
	sev := strings.ToUpper(strings.TrimSpace(a.Severity))
	if sev == "" {
		sev = "ALARM"
	}
	what := strings.TrimSpace(a.TagAlias)
	if what == "" {
		what = "OpenEdge"
	}
	title := sev + " · " + what
	if strings.EqualFold(a.Status, "CLEARED") {
		title = "OK · " + what
	}
	body := strings.TrimSpace(a.Description)
	if a.Value != 0 || a.Threshold != 0 {
		v := strconv.FormatFloat(a.Value, 'g', 6, 64)
		if a.Threshold != 0 {
			v += " / " + strconv.FormatFloat(a.Threshold, 'g', 6, 64)
		}
		if body == "" {
			body = v
		} else {
			body += " (" + v + ")"
		}
	}
	p := Payload{
		Title: clip(title, 120), Body: clip(body, 600),
		Severity: strings.ToLower(strings.TrimSpace(a.Severity)), Status: strings.ToUpper(strings.TrimSpace(a.Status)),
		URL: "/alarms", TS: a.OccurredAt.UnixMilli(),
	}
	if a.OccurredAt.IsZero() {
		p.TS = time.Now().UnixMilli()
	}
	if a.AlarmID > 0 {
		p.AlarmID = a.AlarmID
		p.URL = fmt.Sprintf("/alarms/%d", a.AlarmID)
		p.Tag = fmt.Sprintf("alarm-%d", a.AlarmID)
	} else {
		p.Tag = "openedge-" + strings.ToLower(clip(strings.Map(topicRune, what), 40))
	}
	return p
}

// Encode marshals the payload within maxPayload, shortening the body if it
// must.
func (p *Payload) Encode() ([]byte, error) {
	q := *p
	for {
		b, err := json.Marshal(&q)
		if err != nil {
			return nil, err
		}
		if len(b) <= maxPayload || q.Body == "" {
			return b, nil
		}
		q.Body = clip(q.Body, len(q.Body)-(len(b)-maxPayload)-16)
	}
}

// Topic is the Topic header: a push service keeps only the latest pending
// message of a topic for a device that is offline (32 URL-safe characters).
func (p *Payload) Topic() string {
	return clip(strings.Map(topicRune, p.Tag), 32)
}

func topicRune(r rune) rune {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		return r
	}
	return '-'
}

// Urgency maps severity to the Urgency header: a critical alarm wakes a
// phone in battery saving, an informational one waits.
func Urgency(severity string) string {
	switch Rank(severity) {
	case 3, 2:
		return "high"
	case 1:
		return "normal"
	}
	return "low"
}
