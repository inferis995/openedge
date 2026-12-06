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
