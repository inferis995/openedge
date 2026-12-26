package mbus

import (
	"context"
	"errors"
	"strings"
)

// Found is a meter that a search found: where it answers, and what it said.
type Found struct {
	Meter
	Telegram *Telegram
	Err      error // why it did not say it
}

// ScanPrimary asks the primary addresses from low to high whether a meter is
// there, and reads it.
func (c *Client) ScanPrimary(ctx context.Context, low, high int, found func(Found)) error {
	for a := max(low, 0); a <= min(high, MaxPrimary); a++ {
		err := c.talk(ctx, func(ctx context.Context) error { return c.reset(ctx, byte(a), 1) })
		if errors.Is(err, ErrNoAnswer) {
			continue
		}
		f := Found{Meter: Meter{Primary: a}, Err: err}
		if err == nil {
			f.Telegram, f.Err = c.Read(ctx, f.Meter)
		}
		if fatal(ctx, f.Err) {
			return f.Err
		}
		found(f)
	}
	return nil
}

func fatal(ctx context.Context, err error) bool {
	return err != nil && (ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.As(err, new(LinkError)))
}

// ScanSecondary finds the meters by their identification number, one digit
// after the other: 1FFFFFFF calls all those that begin with 1. If one answers
// it is read; if more do, the next digit tells them apart. The acknowledgements
// of two meters can look like one: then their data collides.
func (c *Client) ScanSecondary(ctx context.Context, found func(Found)) error {
	return c.search(ctx, "", found)
}

func (c *Client) search(ctx context.Context, prefix string, found func(Found)) error {
	for _, digit := range "0123456789" {
		id := prefix + string(digit)
		var t *Telegram
		err := c.talk(ctx, func(ctx context.Context) error {
			err := c.choose(ctx, id+strings.Repeat("F", 8-len(id)), 1)
			if err == nil {
				t, err = c.data(ctx, addrSecondary, "", 1)
			} else if errors.Is(err, ErrNoAnswer) {
				err = errNobody
			}
			return err
		})
		switch {
		case errors.Is(err, errNobody):
		case fatal(ctx, err):
			return err
		case err == nil && t.Header.ID != "":
			found(Found{Meter: Meter{Primary: -1, Secondary: t.Header.ID}, Telegram: t})
		case len(id) < 8:
			if err = c.search(ctx, id, found); err != nil {
				return err
			}
		default: // two meters with the same number, or one that does not say its data
			found(Found{Meter: Meter{Primary: -1, Secondary: id}, Telegram: t, Err: err})
		}
	}
	return nil
}

var errNobody = errors.New("no meter answers")
