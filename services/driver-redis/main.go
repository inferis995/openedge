// driver-redis reads and writes the values that a program of the plant keeps
// in a Redis server (docs/drivers/REDIS.md): one gateway, one server. What it
// shares with the other drivers is internal/fielddriver.
package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"

	"github.com/ralph/industrial-edge-middleware/internal/connconfig"
	"github.com/ralph/industrial-edge-middleware/internal/fielddriver"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/rediskey"
)

const (
	// atOnce is how many values are asked for in one command: Redis does
	// nothing else while it answers one.
	atOnce = 500
)

func main() { fielddriver.Main("redis", newProtocol) }

func newProtocol(r *fielddriver.Runtime) fielddriver.Protocol { return &protocol{r: r} }

type protocol struct {
	r         *fielddriver.Runtime
	client    *redis.Client
	addresses map[int]rediskey.Address
}

// Configure takes the server's address and every tag's.
func (p *protocol) Configure(_ context.Context, cfg *fielddriver.Config) error {
	if cfg.ConnectionChanged || p.client == nil {
		p.Close()
		o, err := rediskey.ParseConfig(cfg.Connection())
		if err != nil {
			return err
		}
		p.client = redis.NewClient(o)
	}
	p.addresses = make(map[int]rediskey.Address, len(cfg.Tags))
	for i := range cfg.Tags {
		t := &cfg.Tags[i]
		a, err := rediskey.Parse(t.Code)
		if err != nil {
			cfg.Reject(t.ID, err)
			continue
		}
		p.addresses[t.ID] = a
	}
	return nil
}

// Close ends the connection.
func (p *protocol) Close() {
	if p.client != nil {
		_ = p.client.Close()
		p.client = nil
	}
}

// question is one command: keys that hold a string, or the fields of a hash.
type question struct {
	hash  string // "" for the keys
	names []string
	tags  []int
}

func (p *protocol) plan(tags []*models.Tag) []*question {
	var plan []*question
	last := map[string]*question{} // by hash
	for _, t := range tags {
		hash, name := "", p.addresses[t.ID].Key
		if f := p.addresses[t.ID].Field; f != "" {
			hash, name = name, f
		}
		q := last[hash]
		if q == nil || len(q.names) == atOnce {
			q = &question{hash: hash}
			last[hash] = q
			plan = append(plan, q)
		}
		q.names, q.tags = append(q.names, name), append(q.tags, t.ID)
	}
	return plan
}

// Scan reads a group of tags in one exchange.
func (p *protocol) Scan(ctx context.Context, g *fielddriver.Group) error {
	if len(g.Tags) == 0 {
		return p.explain(p.client.Ping(ctx).Err())
	}
	plan, ok := g.Plan.([]*question)
	if !ok {
		plan = p.plan(g.Tags)
		g.Plan = plan
	}
	for len(plan) > 0 {
		answers, err := p.ask(ctx, plan)
		if err != nil {
			return p.explain(err)
		}
		// One key that the user cannot read has the whole command refused:
		// they are asked for again one by one.
		var alone []*question
		for i, q := range plan {
			if q.hash == "" && len(q.names) > 1 && answers[i].Err() != nil {
				for j := range q.names {
					alone = append(alone, &question{names: q.names[j : j+1], tags: q.tags[j : j+1]})
				}
				continue
			}
			p.report(q, answers[i])
		}
		plan = alone
	}
	return nil
}

// ask sends the questions together. The answers can have an error that is only
// theirs (refused); any other is of the whole server.
func (p *protocol) ask(ctx context.Context, questions []*question) ([]*redis.SliceCmd, error) {
	answers := make([]*redis.SliceCmd, len(questions))
	_, _ = p.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, q := range questions {
			if q.hash == "" {
				answers[i] = pipe.MGet(ctx, q.names...)
			} else {
				answers[i] = pipe.HMGet(ctx, q.hash, q.names...)
			}
		}
		return nil
	})
	for _, a := range answers {
		if err := a.Err(); err != nil && refused(err) == nil {
			return nil, err
		}
	}
	return answers, nil
}

func (p *protocol) report(q *question, answer *redis.SliceCmd) {
	for i, tag := range q.tags {
		r := fielddriver.Reading{Tag: tag, Err: refused(answer.Err())}
		if r.Err == nil {
			if r.Value = answer.Val()[i]; r.Value == nil {
				r.Err = missing(q.hash, q.names[i])
			}
		}
		p.r.Report(r)
	}
}

func missing(hash, name string) error {
	err := fmt.Errorf("there is no key %q, or it does not hold a string: the field of a hash is written key#field", name)
	if hash != "" {
		err = fmt.Errorf("the hash %q has no field %q", hash, name)
	}
	return fielddriver.Fault{Reason: models.ReasonNoData, Err: err}
}

// refused is what is wrong with a key when the server answers and refuses it;
// nil when the error is not of the key.
func refused(err error) error {
	switch {
	case redis.HasErrorPrefix(err, "WRONGTYPE"):
		return fielddriver.ConfigFault("the key holds something else (a value is a string, or a field of a hash written key#field): %w", err)
	case redis.IsPermissionError(err):
		return fmt.Errorf("the gateway's user is not allowed to do this: %w", err)
	}
	return nil
}

func (p *protocol) explain(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("the Redis server %s: %w", p.client.Options().Addr, connconfig.Explain(err))
}

// Write writes a value and reads it back. The key keeps its expiry, and one
// that holds something else is left as it is.
func (p *protocol) Write(ctx context.Context, w *fielddriver.Write) (fielddriver.Written, error) {
	if w.Release {
		return fielddriver.Written{}, errors.New("a point is released on BACnet only")
	}
	a, value := p.addresses[w.Tag.ID], text(w.Value)
	var err error
	if a.Field != "" {
		err = p.client.HSet(ctx, a.Key, a.Field, value).Err()
	} else {
		// With Get, a key that is not a string is refused and not replaced.
		err = p.client.SetArgs(ctx, a.Key, value, redis.SetArgs{KeepTTL: true, Get: true}).Err()
	}
	switch {
	case redis.HasErrorPrefix(err, "ERR syntax"):
		return fielddriver.Written{}, fmt.Errorf("the server is older than Redis 6.2, which this write needs: %w", err)
	case refused(err) != nil:
		return fielddriver.Written{}, refused(err)
	case err != nil && !errors.Is(err, redis.Nil):
		return fielddriver.Written{}, p.explain(err)
	}
	var back string
	if a.Field != "" {
		back, err = p.client.HGet(ctx, a.Key, a.Field).Result()
	} else {
		back, err = p.client.Get(ctx, a.Key).Result()
	}
	done := fielddriver.Written{ReadErr: err}
	if err == nil {
		done.Read = back
	}
	return done, nil
}

// text is a value as the programs that use Redis write it.
func text(v interface{}) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}
