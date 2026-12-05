package mbus

import (
	"context"
	"errors"
	"strings"
)

// Found is a meter a scan found: where it answers and what it said.
type Found struct {
	Primary   int       `json:"primary"` // -1 when reached by secondary address only
	Secondary string    `json:"secondary"`
	Telegram  *Telegram `json:"telegram"`
	Err       string    `json:"error,omitempty"`
}

// ScanPrimary asks every primary address from low to high: SND_NKE, and
// for an address that acknowledges, its data. Address 0 answered by
// several meters (unconfigured ones) is a collision, left to the
// secondary search.
func (c *Client) ScanPrimary(ctx context.Context, low, high int, found func(Found)) error {
	if low < 0 {
		low = 0
	}
	if high > MaxPrimary {
		high = MaxPrimary
	}
	for a := low; a <= high; a++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := c.Ping(ctx, byte(a))
		if errors.Is(err, ErrNoAnswer) || errors.Is(err, ErrCollision) {
			continue
		}
		if err != nil {
			return err
		}
		f := Found{Primary: a}
		t, err := c.Read(ctx, byte(a))
		if err != nil {
			f.Err = err.Error()
		}
		if t != nil {
			f.Telegram, f.Secondary = t, t.Header.ID
		}
		found(f)
	}
	return nil
}

// ScanSecondary finds the meters by secondary address: a mask with one
// more digit fixed at a time ("1FFFFFFF", then "10FFFFFF" …). One meter
// acknowledging a mask is read at once; several (a collision) narrow the
// mask further; none moves to the next digit.
func (c *Client) ScanSecondary(ctx context.Context, found func(Found)) error {
	seen := map[string]bool{}
	var probe func(prefix string) error
	probe = func(prefix string) error {
		for d := byte('0'); d <= '9'; d++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			mask := prefix + string(d) + strings.Repeat("F", 7-len(prefix))
			err := c.Select(ctx, mask)
			switch {
			case errors.Is(err, ErrNoAnswer):
				continue
			case errors.Is(err, ErrCollision):
				if len(prefix) < 7 {
					if perr := probe(prefix + string(d)); perr != nil {
						return perr
					}
				}
				continue
			case err != nil:
				return err
			}
			t, err := c.Read(ctx, AddrSecondary)
			f := Found{Primary: -1}
			if err != nil {
				f.Err = err.Error()
			}
			if t != nil {
				f.Telegram, f.Secondary = t, t.Header.ID
			}
			if f.Secondary == "" || !seen[f.Secondary] {
				seen[f.Secondary] = true
				found(f)
			}
		}
		return nil
	}
	return probe("")
}

// ReadSecondary selects a meter by its full secondary address and reads it.
func (c *Client) ReadSecondary(ctx context.Context, id string) (*Telegram, error) {
	if err := c.Select(ctx, id); err != nil {
		return nil, err
	}
	return c.Read(ctx, AddrSecondary)
}
