package sequences

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/calc"
)

// Conditions are expressions of internal/calc, evaluated on the live values.

// Values reads a tag's live value; ok false when it has none.
type Values func(tagID int) (calc.Sample, bool)

// liveSource is a calc.Source on the live values: no history (a condition
// takes no window function).
type liveSource struct{ values Values }

func (s liveSource) Current(id int) (calc.Sample, bool) {
	if s.values == nil {
		return calc.Sample{}, false
	}
	return s.values(id)
}

func (liveSource) Window(int, int64, int64) []calc.Sample { return nil }

// Compile checks the expressions of a definition against the organization's
// tags and answers how their names were resolved (kept with the definition,
// so a renamed tag keeps working). A window function is refused.
func Compile(res calc.Resolver, exprs []string) (map[string]int, error) {
	bindings := map[string]int{}
	for _, src := range exprs {
		p, err := calc.Compile(src, res, nil)
		if err != nil {
			return nil, err
		}
		if len(p.Windows) > 0 {
			return nil, fmt.Errorf("%w: %q: window functions are not accepted in a condition; "+
				"compute the value in a calculated tag and read that tag", calc.ErrSyntax, src)
		}
		for k, v := range p.Bindings {
			bindings[k] = v
		}
	}
	return bindings, nil
}

// program is a compiled condition: calc programs are not safe for
// concurrent use, so each is evaluated under its lock.
type program struct {
	mu  sync.Mutex
	p   *calc.Program
	err error
}

// programs caches the compiled conditions by expression and bindings.
type programs struct {
	mu sync.Mutex
	m  map[string]*program
}

const maxPrograms = 4096

func (c *programs) get(expr string, bindings map[string]int) *program {
	b, _ := json.Marshal(bindings) // map keys are sorted
	key := expr + "\x00" + string(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) > maxPrograms {
		c.m = map[string]*program{}
	}
	if p, ok := c.m[key]; ok {
		return p
	}
	p := &program{}
	// Names are resolved by the bindings saved with the definition; t<id>
	// is accepted as written (the definition was checked when saved).
	p.p, p.err = calc.Compile(expr, nil, bindings)
	c.m[key] = p
	return p
}

// evaluate evaluates a condition on values at now. Bad quality, no value,
// an error: unknown.
func (c *programs) evaluate(expr string, bindings map[string]int, values Values, now time.Time) CondResult {
	p := c.get(expr, bindings)
	if p.err != nil {
		return CondResult{Error: p.err.Error()}
	}
	p.mu.Lock()
	r := p.p.Eval(liveSource{values: values}, now.UnixMilli())
	p.mu.Unlock()
	if r.Err != nil {
		return CondResult{Error: r.Err.Error()}
	}
	if r.Q == calc.Bad {
		return CondResult{Error: "an input has bad quality"}
	}
	return CondResult{Value: truth(r.V != 0)}
}

func (c *programs) evalAll(list []Condition, bindings map[string]int, values Values, now time.Time) []CondResult {
	out := make([]CondResult, len(list))
	for i := range list {
		out[i] = c.evaluate(list[i].Expression, bindings, values, now)
	}
	return out
}
