package notifications

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// ErrSMTPNotConfigured is returned when there is no SMTP relay to send
// through (Settings → Notifications → Email).
var ErrSMTPNotConfigured = errors.New("SMTP is not configured (Settings → Notifications → Email)")

// Attachment is a file attached to an email.
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// SendMail sends one message with attachments to the given addresses through
// the SMTP relay configured for alarm email, with the same timeouts and TLS
// handling. Every address gets the same message; each is a separate RCPT,
// and the To header lists them all.
func SendMail(ctx context.Context, db *sql.DB, to []string, subject, body string, attachments []Attachment) error {
	cfg, ok := loadSMTPCfg(db)
	if !ok {
		return ErrSMTPNotConfigured
	}
	if len(to) == 0 {
		return nil
	}
	for _, a := range to {
		if strings.ContainsAny(a, "\r\n") {
			return fmt.Errorf("invalid recipient address")
		}
	}
	msg, err := buildMIME(cfg.from, to, subject, body, attachments, time.Now())
	if err != nil {
		return err
	}
	ch := &emailChannel{host: cfg.host, port: cfg.port, username: cfg.username, password: cfg.password,
		from: cfg.from, to: to, useTLS: cfg.useTLS}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		// Attachments of a few megabytes take longer than an alarm line.
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	return ch.sendSMTP(ctx, fmt.Sprintf("%s:%d", cfg.host, cfg.port), smtp.PlainAuth("", cfg.username, cfg.password, cfg.host), msg)
}

// SMTPConfigured reports whether SendMail has a relay to use.
func SMTPConfigured(db *sql.DB) bool {
	_, ok := loadSMTPCfg(db)
	return ok
}

// buildMIME writes a multipart/mixed message: a UTF-8 text part and the
// attachments in base64 with 76-character lines.
func buildMIME(from string, to []string, subject, body string, attachments []Attachment, now time.Time) ([]byte, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	domain := "openedge.local"
	if i := strings.LastIndex(from, "@"); i >= 0 {
		domain = strings.Trim(from[i+1:], "<> ")
	}
	h := []string{
		"From: " + from,
		"To: " + strings.Join(to, ", "),
		"Subject: " + mime.QEncoding.Encode("utf-8", subject),
		"Date: " + now.Format(time.RFC1123Z),
		"Message-ID: <" + hex.EncodeToString(id) + "@" + domain + ">",
		"MIME-Version: 1.0",
		"Content-Type: multipart/mixed; boundary=" + mw.Boundary(),
	}
	head := strings.Join(h, "\r\n") + "\r\n\r\n"

	tp, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=UTF-8"},
		"Content-Transfer-Encoding": {"base64"},
	})
	if err != nil {
		return nil, err
	}
	if err := writeBase64Lines(tp, []byte(body)); err != nil {
		return nil, err
	}
	for _, a := range attachments {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		name := mime.QEncoding.Encode("utf-8", a.Filename)
		ap, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {fmt.Sprintf("%s; name=%q", ct, name)},
			"Content-Disposition":       {fmt.Sprintf("attachment; filename=%q", name)},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return nil, err
		}
		if err := writeBase64Lines(ap, a.Data); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return append([]byte(head), buf.Bytes()...), nil
}

func writeBase64Lines(w interface{ Write([]byte) (int, error) }, data []byte) error {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		if _, err := w.Write([]byte(enc[:76] + "\r\n")); err != nil {
			return err
		}
		enc = enc[76:]
	}
	_, err := w.Write([]byte(enc + "\r\n"))
	return err
}
