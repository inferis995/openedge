package notifications

import (
	"errors"
	"fmt"
	"net/http"
	"net/textproto"
	"net/url"

	"github.com/ralph/industrial-edge-middleware/internal/netguard"
)

// statusError is a channel's answer that is not a success.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

func refused(code int, format string, a ...interface{}) error {
	return &statusError{code: code, msg: fmt.Sprintf(format, a...)}
}

// withoutURL drops the address from an HTTP client's error: a webhook's URL
// and Telegram's are credentials, and these errors reach the log and the page.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// transient says whether sending the same thing again later may work: the
// network, a timeout, a server in trouble. A refusal (a revoked webhook, bad
// credentials, an unknown chat) does not change by itself.
func transient(err error) bool {
	if errors.Is(err, ErrSMTPNotConfigured) || netguard.IsBlocked(err) {
		return false
	}
	var he *statusError
	if errors.As(err, &he) {
		return he.code >= 500 || he.code == http.StatusRequestTimeout || he.code == http.StatusTooEarly || he.code == http.StatusTooManyRequests
	}
	var se *textproto.Error // SMTP: 4yz is "try again", 5yz is "no"
	if errors.As(err, &se) {
		return se.Code < 500
	}
	return true
}
