package notifications

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// A report email parses back into its text and its files, byte for byte,
// with an accented subject and file name intact.
func TestBuildMIMEWithAttachments(t *testing.T) {
	pdf := bytes.Repeat([]byte("%PDF-1.7 \x00\xff"), 500)
	msg, err := buildMIME("openedge@example.test", []string{"a@example.test", "b@example.test"},
		"[OpenEdge] Qualità — dicembre", "Report del mese.\n", []Attachment{
			{Filename: "qualità_2026-12.pdf", ContentType: "application/pdf", Data: pdf},
			{Filename: "q.xlsx", ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", Data: []byte("PK\x03\x04")},
		}, time.Date(2026, 12, 6, 7, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(bytes.NewReader(msg))
	if err != nil {
		t.Fatal(err)
	}
	dec := new(mime.WordDecoder)
	if subj, _ := dec.DecodeHeader(m.Header.Get("Subject")); subj != "[OpenEdge] Qualità — dicembre" {
		t.Errorf("subject %q", subj)
	}
	if to := m.Header.Get("To"); to != "a@example.test, b@example.test" {
		t.Errorf("to %q", to)
	}
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	var parts []string
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(p)
		data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(raw), "\r\n", ""))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\r\n") {
			if len(line) > 76 {
				t.Fatalf("a base64 line of %d characters", len(line))
			}
		}
		name, _ := dec.DecodeHeader(p.FileName())
		parts = append(parts, name)
		if name == "qualità_2026-12.pdf" && !bytes.Equal(data, pdf) {
			t.Error("the PDF changed on the way")
		}
		if name == "" && string(data) != "Report del mese.\n" {
			t.Errorf("body %q", data)
		}
	}
	if strings.Join(parts, "|") != "|qualità_2026-12.pdf|q.xlsx" {
		t.Errorf("parts %q", parts)
	}
}

// readMail is the subject and the text of a message as a mail client shows
// them.
func readMail(t *testing.T, msg string) (subject, body string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(msg))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ = new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := multipart.NewReader(m.Body, params["boundary"]).NextPart()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, p))
	if err != nil {
		t.Fatal(err)
	}
	return subject, string(b)
}

// What a person typed as the name of a tag stays in the subject: it does not
// become a header, nor the text of the message.
func TestATagNameIsNotAHeader(t *testing.T) {
	name := "temp\r\nBcc: everyone@example.test\r\n\r\nHello"
	msg, err := buildMIME("openedge@example.test", []string{"a@example.test"}, "[OpenEdge] "+name, "Tag: "+name, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(bytes.NewReader(msg))
	if err != nil {
		t.Fatal(err)
	}
	if bcc := m.Header.Get("Bcc"); bcc != "" {
		t.Errorf("a header from a tag's name: Bcc: %s", bcc)
	}
	if m.Header.Get("Date") == "" || m.Header.Get("Message-Id") == "" {
		t.Error("without a date and an id a relay may refuse the message")
	}
	if subject, body := readMail(t, string(msg)); subject != "[OpenEdge] "+name || body != "Tag: "+name {
		t.Errorf("%q, %q", subject, body)
	}
}

// The links of the emails go where browsers reach OpenEdge, as configured.
func TestPublicLink(t *testing.T) {
	for _, c := range []struct{ url, host, origins, want string }{
		{"https://scada.example.test/", "other.example.test", "", "https://scada.example.test/x?a=1"},
		{"", "scada.example.test", "http://10.0.0.5:3000", "https://scada.example.test/x?a=1"},
		{"", "", "http://10.0.0.5:3000,http://localhost:3000", "http://10.0.0.5:3000/x?a=1"},
		{"", "", "*", "http://localhost:3000/x?a=1"},
		{"", "", "", "http://localhost:3000/x?a=1"},
	} {
		t.Setenv("OPENEDGE_PUBLIC_URL", c.url)
		t.Setenv("PUBLIC_HOST", c.host)
		t.Setenv("ALLOWED_ORIGINS", c.origins)
		if got := PublicLink("/x?a=1"); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
