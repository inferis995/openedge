package notifications

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

// smtpCfg holds just the fields needed to send transactional email.
// Loaded from global_settings the same way alarm email is, but in a
// lighter struct that doesn't require a full Dispatcher.
type smtpCfg struct {
	host     string
	port     int
	username string
	password string
	from     string
	useTLS   bool
}

func loadSMTPCfg(db *sql.DB) (*smtpCfg, bool) {
	c, err := readSMTPCfg(db)
	return c, err == nil
}

func readSMTPCfg(db *sql.DB) (*smtpCfg, error) {
	cfg, err := loadSettings(db)
	if err != nil {
		return nil, err
	}
	host := strings.TrimSpace(cfg["notif_email_smtp_host"])
	from := strings.TrimSpace(cfg["notif_email_from"])
	if host == "" || from == "" || !strings.EqualFold(cfg["notif_email_enabled"], "true") {
		return nil, ErrSMTPNotConfigured
	}
	port := 587
	if p, err := strconv.Atoi(cfg["notif_email_smtp_port"]); err == nil && p > 0 {
		port = p
	}
	return &smtpCfg{
		host:     host,
		port:     port,
		username: cfg["notif_email_username"],
		password: cfg["notif_email_password"],
		from:     from,
		useTLS:   strings.EqualFold(cfg["notif_email_use_tls"], "true"),
	}, nil
}

// SendPasswordResetEmail sends a password reset link to the given address.
func SendPasswordResetEmail(db *sql.DB, recipientEmail, username, resetURL string) {
	cfg, ok := loadSMTPCfg(db)
	if !ok {
		slog.Warn("password reset email skipped — SMTP not configured", "recipient", recipientEmail)
		return
	}

	subject := "OpenEdge — password reset request"
	body := fmt.Sprintf(`Hello %s,

A password reset was requested for your OpenEdge account.

Click the link below to set a new password (valid for 1 hour):

  %s

If you did not request this, you can safely ignore this email.
Your password will not be changed.
`, username, resetURL)

	if sendErr := cfg.send(recipientEmail, subject, body); sendErr != nil {
		slog.Error("password reset email send failed", "recipient", recipientEmail, "err", sendErr)
	} else {
		slog.Info("password reset email sent", "recipient", recipientEmail)
	}
}

// SendInviteEmail sends a user-invite link to the given recipient address.
// It reuses the SMTP settings from global_settings (the same settings used
// for alarm email). If SMTP is not configured the error is logged and the
// invite token is still returned to the caller so they can share it manually.
func SendInviteEmail(db *sql.DB, recipientEmail, inviteURL string) {
	cfg, ok := loadSMTPCfg(db)
	if !ok {
		slog.Warn("invite email skipped — SMTP not configured", "recipient", recipientEmail)
		return
	}

	subject := "You've been invited to OpenEdge"
	body := fmt.Sprintf(`You have been invited to join OpenEdge.

Click the link below to create your account (valid for 7 days):

  %s

If you did not expect this invitation, ignore this email.
`, inviteURL)

	if sendErr := cfg.send(recipientEmail, subject, body); sendErr != nil {
		slog.Error("invite email send failed", "recipient", recipientEmail, "err", sendErr)
	} else {
		slog.Info("invite email sent", "recipient", recipientEmail)
	}
}

// PublicLink is the address of a page of the interface, for whoever reads it
// outside a browser: OPENEDGE_PUBLIC_URL, else https://PUBLIC_HOST, else the
// first of ALLOWED_ORIGINS, which are the addresses browsers use. Never what a
// request says: whoever asks for somebody else's password reset would choose
// where the link goes.
func PublicLink(path string) string {
	base := strings.TrimSpace(os.Getenv("OPENEDGE_PUBLIC_URL"))
	if base == "" {
		if host := strings.TrimSpace(os.Getenv("PUBLIC_HOST")); host != "" {
			base = "https://" + host
		}
	}
	if base == "" {
		first, _, _ := strings.Cut(os.Getenv("ALLOWED_ORIGINS"), ",")
		if base = strings.TrimSpace(first); base == "" || base == "*" {
			base = "http://localhost:3000"
		}
	}
	return strings.TrimRight(base, "/") + path
}

// send delivers one message, within smtpSessionTimeout.
func (c *smtpCfg) send(to, subject, body string) error {
	msg, err := buildMIME(c.from, []string{to}, subject, body, nil, time.Now())
	if err != nil {
		return err
	}
	ch := &emailChannel{host: c.host, port: c.port, username: c.username, password: c.password,
		from: c.from, to: []string{to}, useTLS: c.useTLS}
	return ch.sendSMTP(context.Background(), fmt.Sprintf("%s:%d", c.host, c.port),
		smtp.PlainAuth("", c.username, c.password, c.host), msg)
}
