// Package calc is OpenEdge's calculated tags and rules: expressions over the
// values of other tags of the same organization, evaluated where every value
// passes (engine-historian), with window functions (delta, avg, min, max,
// integral, counter_delta), quality propagation and a dependency graph.
//
// An expression is compiled once (github.com/expr-lang/expr, MIT) into a
// sandboxed program: no builtins but the ones listed in docs/modules/CALCULATED_TAGS.md,
// no loops, no access to anything but the tags the expression names, a bounded
// number of nodes and a bounded memory budget. Tags are named by id (t42,
// tag(42)) or by alias (pump_power, tag("Pump power")); the compiler resolves
// every name once, against the organization only, and the program reads the
// tags by id from then on.
//
// docs/modules/CALCULATED_TAGS.md is the reference.
package calc

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/checker"
	"github.com/expr-lang/expr/compiler"
	"github.com/expr-lang/expr/conf"
	"github.com/expr-lang/expr/optimizer"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// Quality codes, as in the rest of the platform (models.TagPayload.Quality).
const (
	Good      = 0
	Uncertain = 1
	Bad       = 2
)

// Limits of an expression.
const (
	// MaxExpressionLength is the longest expression accepted, in bytes.
	MaxExpressionLength = 4096
	// MaxNodes bounds the size of the compiled tree.
	MaxNodes = 500
	// MaxWindow is the longest window a function may look back over.
	MaxWindow = 24 * time.Hour
	// MinWindow is the shortest.
	MinWindow = time.Second
	// MaxInputs is the most tags one expression may name.
	MaxInputs = 64
	// memoryBudget bounds what one evaluation may allocate (arrays, strings).
	memoryBudget = 100_000
)

// Sample is one value of a tag: when (epoch ms), what, and how good.
type Sample struct {
	Ts int64
	V  float64
	Q  int
}

// Source is where a program reads its tags: the engine's in-memory state, or,
// for a test from the API, the live values and the history.
type Source interface {
	// Current is the tag's latest value.
	Current(tagID int) (Sample, bool)
	// Window is the tag's samples with from < Ts <= to, ascending, preceded by
	// the last sample at or before from when there is one (the value held when
	// the window opens).
	Window(tagID int, from, to int64) []Sample
}

// Measurer is a Source that works out itself what a tag did over (from, to],
// from more samples than it can list. top is the largest value the counter
// can show, 0 when it is not known.
type Measurer interface {
	Measure(tagID int, from, to int64, top float64) Figures
}

func measure(src Source, tagID int, from, to int64, top float64) Figures {
	if m, ok := src.(Measurer); ok {
		return m.Measure(tagID, from, to, top)
	}
	return Measure(src.Window(tagID, from, to), from, to, top)
}

// Resolver names the tags an expression may use: the organization's own.
type Resolver interface {
	// ByAlias is the tag with this alias, exactly or else ignoring case;
	// an error when there is none or more than one.
	ByAlias(alias string) (int, error)
	// Has says whether the organization has a tag with this id.
	Has(id int) bool
}

// Program is a compiled expression. Not safe for concurrent use: the engine
// evaluates each program on one goroutine only.
type Program struct {
	Source string
	// Inputs is every tag the expression names, ascending.
	Inputs []int
	// Bindings is how each name was resolved (alias or tNN → tag id), kept
	// with the definition so a renamed tag does not break the expression.
	Bindings map[string]int
	// Windows is, per tag used in a window function, the longest window.
	Windows map[int]time.Duration
	// Counters is, per tag, the largest values counter_delta() is given.
	Counters map[int][]float64

	prog *vm.Program
	rt   *runtime
	vm   vm.VM
}

// Result is one evaluation.
type Result struct {
	V float64
	// IsBool: the expression is a condition (true is 1, false is 0).
	IsBool bool
	Q      int
	// Err says why the value is bad, or why there is none.
	Err error
}

// runtime is what the program's functions read during one evaluation.
type runtime struct {
	src     Source
	now     int64
	q       int
	missing int // a tag with no value yet, for the error message
	errMsg  string
}

func (r *runtime) taint(q int) {
	if q > r.q {
		r.q = q
	}
}

// ErrSyntax wraps everything that is wrong with an expression as written.
var ErrSyntax = errors.New("invalid expression")

// Bindings lets a stored definition resolve its names as they were resolved
// when it was saved: a tag renamed since keeps working.
type Bindings map[string]int

// Compile compiles an expression for one organization. bound, when given,
// resolves names first (the bindings stored with a definition); the resolver
// is asked for the rest.
func Compile(src string, res Resolver, bound Bindings) (*Program, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("%w: the expression is empty", ErrSyntax)
	}
	if len(src) > MaxExpressionLength {
		return nil, fmt.Errorf("%w: longer than %d characters", ErrSyntax, MaxExpressionLength)
	}
	p := &Program{Source: src, Bindings: map[string]int{}, Windows: map[int]time.Duration{}, Counters: map[int][]float64{}, rt: &runtime{}}

	config := conf.CreateNew()
	for _, op := range p.options() {
		op(config)
	}
	for name := range config.Disabled {
		delete(config.Builtins, name)
	}
	config.Check()

	tree, err := parser.ParseWithConfig(src, config)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSyntax, err)
	}
	rw := &rewriter{res: res, bound: bound, prog: p, inputs: map[int]bool{}}
	rw.node(&tree.Node)
	if rw.err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSyntax, rw.err)
	}
	if len(rw.inputs) == 0 {
		return nil, fmt.Errorf("%w: the expression names no tag", ErrSyntax)
	}
	if len(rw.inputs) > MaxInputs {
		return nil, fmt.Errorf("%w: more than %d tags", ErrSyntax, MaxInputs)
	}
	for id := range rw.inputs {
		p.Inputs = append(p.Inputs, id)
	}
	sortInts(p.Inputs)

	if _, err = checker.Check(tree, config); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSyntax, err)
	}
	if err = optimizer.Optimize(&tree.Node, config); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSyntax, err)
	}
	prog, err := compiler.Compile(tree, config)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSyntax, err)
	}
	p.prog = prog
	p.vm.MemoryBudget = memoryBudget
	return p, nil
}

// Eval evaluates the program at now (epoch ms) on src.
func (p *Program) Eval(src Source, now int64) (res Result) {
	rt := p.rt
	rt.src, rt.now, rt.q, rt.missing, rt.errMsg = src, now, Good, 0, ""
	defer func() {
		if r := recover(); r != nil {
			res = Result{Q: Bad, Err: fmt.Errorf("evaluation failed: %v", r)}
		}
		rt.src = nil
	}()
	out, err := p.vm.Run(p.prog, nil)
	if err != nil {
		return Result{Q: Bad, Err: err}
	}
	res.Q = rt.q
	switch v := out.(type) {
	case bool:
		res.IsBool = true
		if v {
			res.V = 1
		}
	case float64:
		res.V = v
	case int:
		res.V = float64(v)
	case int64:
		res.V = float64(v)
	case nil:
		return Result{Q: Bad, Err: errors.New("the expression gave no value")}
	default:
		return Result{Q: Bad, Err: fmt.Errorf("the expression gave a %T, not a number", out)}
	}
	if math.IsNaN(res.V) || math.IsInf(res.V, 0) {
		res.Q = Bad
		res.Err = errors.New("the result is not a finite number (a division by zero?)")
		res.V = 0
	}
	if res.Q == Bad && res.Err == nil {
		switch {
		case rt.errMsg != "":
			res.Err = errors.New(rt.errMsg)
		case rt.missing > 0:
			res.Err = fmt.Errorf("tag %d has no value yet", rt.missing)
		default:
			res.Err = errors.New("an input has bad quality")
		}
	}
	return res
}

// ---- rewriting ---------------------------------------------------------------

// The functions that take a tag rather than its value.
var tagFunctions = map[string]bool{
	"delta": true, "avg": true, "integral": true, "counter_delta": true,
	"quality": true, "good": true, "age": true,
}

// rewriter resolves the names of an expression into tag ids and turns
// every tag reference into a call of an internal function with the id.
// The internal functions start with "__", which no name written by a user
// may: an expression cannot read a tag it did not name.
type rewriter struct {
	res    Resolver
	bound  Bindings
	prog   *Program
	inputs map[int]bool
	locals []string
	err    error
}

func (w *rewriter) fail(format string, a ...any) {
	if w.err == nil {
		w.err = fmt.Errorf(format, a...)
	}
}

func (w *rewriter) local(name string) bool {
	for i := len(w.locals) - 1; i >= 0; i-- {
		if w.locals[i] == name {
			return true
		}
	}
	return false
}

// tagByName resolves a name: a local variable is not a tag; then the
// definition's bindings, an alias, tNN.
func (w *rewriter) tagByName(name string) (int, bool) {
	if id, ok := w.bound[name]; ok {
		w.use(name, id)
		return id, true
	}
	if w.res != nil {
		if id, err := w.res.ByAlias(name); err == nil {
			w.use(name, id)
			return id, true
		} else if !errors.Is(err, ErrUnknownTag) {
			w.fail("%v", err)
			return 0, false
		}
	}
	if len(name) > 1 && (name[0] == 't' || name[0] == 'T') {
		if id, err := strconv.Atoi(name[1:]); err == nil && id > 0 {
			if w.res == nil || w.res.Has(id) {
				w.use(name, id)
				return id, true
			}
			w.fail("tag %d is not a tag of this organization", id)
			return 0, false
		}
	}
	w.fail("unknown name %q: not a tag of this organization (by alias or as t<id>), nor a function", name)
	return 0, false
}

func (w *rewriter) use(name string, id int) {
	w.prog.Bindings[name] = id
	w.inputs[id] = true
}

// tagRef reads the tag argument of a function: a name, or tag(…).
func (w *rewriter) tagRef(n ast.Node, fn string) (int, bool) {
	switch x := n.(type) {
	case *ast.IdentifierNode:
		if w.local(x.Value) {
			w.fail("%s() takes a tag, not the variable %q", fn, x.Value)
			return 0, false
		}
		if strings.HasPrefix(x.Value, "_") || strings.HasPrefix(x.Value, "$") {
			w.fail("%q is not a name an expression may use", x.Value)
			return 0, false
		}
		return w.tagByName(x.Value)
	case *ast.CallNode:
		if id, ok := x.Callee.(*ast.IdentifierNode); ok && id.Value == "tag" {
			return w.tagCall(x)
		}
	}
	w.fail("%s() takes a tag as its first argument (a name, t<id> or tag(\"…\"))", fn)
	return 0, false
}

// tagCall resolves tag("alias") and tag(42).
func (w *rewriter) tagCall(c *ast.CallNode) (int, bool) {
	if len(c.Arguments) != 1 {
		w.fail("tag() takes one argument, an alias or an id")
		return 0, false
	}
	switch a := c.Arguments[0].(type) {
	case *ast.StringNode:
		key := "tag(" + strconv.Quote(a.Value) + ")"
		if id, ok := w.bound[key]; ok {
			w.use(key, id)
			return id, true
		}
		if w.res == nil {
			w.fail("unknown tag %q", a.Value)
			return 0, false
		}
		id, err := w.res.ByAlias(a.Value)
		if err != nil {
			w.fail("%v", err)
			return 0, false
		}
		w.use(key, id)
		return id, true
	case *ast.IntegerNode:
		if a.Value <= 0 || (w.res != nil && !w.res.Has(a.Value)) {
			w.fail("tag %d is not a tag of this organization", a.Value)
			return 0, false
		}
		w.use("t"+strconv.Itoa(a.Value), a.Value)
		return a.Value, true
	}
	w.fail("tag() takes a quoted alias or a number")
	return 0, false
}

// duration reads a window: a quoted Go duration ("90s", "15m", "1h") or days ("1d").
func (w *rewriter) duration(n ast.Node, fn string) (time.Duration, bool) {
	s, ok := n.(*ast.StringNode)
	if !ok {
		w.fail("%s(): the window is a quoted duration, like \"15m\"", fn)
		return 0, false
	}
	d, err := ParseWindow(s.Value)
	if err != nil {
		w.fail("%s(): %v", fn, err)
		return 0, false
	}
	return d, true
}

// ParseWindow reads a window duration: Go's syntax, or a number of days.
func ParseWindow(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	var d time.Duration
	if strings.HasSuffix(s, "d") {
		n, err := strconv.ParseFloat(strings.TrimSuffix(s, "d"), 64)
		if err != nil {
			return 0, fmt.Errorf("unreadable window %q", s)
		}
		d = time.Duration(n * float64(24*time.Hour))
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return 0, fmt.Errorf("unreadable window %q (write it like \"30s\", \"15m\", \"1h\")", s)
		}
	}
	if d < MinWindow || d > MaxWindow {
		return 0, fmt.Errorf("window %q is out of range (%s to %s)", s, MinWindow, MaxWindow)
	}
	return d, nil
}

func intNode(v int) ast.Node { return &ast.IntegerNode{Value: v} }
func call(name string, args ...ast.Node) ast.Node {
	return &ast.CallNode{Callee: &ast.IdentifierNode{Value: name}, Arguments: args}
}

func (w *rewriter) window(id int, d time.Duration) {
	if d > w.prog.Windows[id] {
		w.prog.Windows[id] = d
	}
}

// node rewrites the tree in place, parents before children.
func (w *rewriter) node(np *ast.Node) {
	if w.err != nil || *np == nil {
		return
	}
	switch n := (*np).(type) {
	case *ast.IdentifierNode:
		name := n.Value
		if strings.HasPrefix(name, "_") || strings.HasPrefix(name, "$") {
			w.fail("%q is not a name an expression may use", name)
			return
		}
		if w.local(name) {
			return
		}
		if id, ok := w.tagByName(name); ok {
			*np = call("__v", intNode(id))
		}
	case *ast.CallNode:
		w.callNode(np, n)
	case *ast.BuiltinNode:
		// Builtins are switched off; the parser makes these only for the
		// predicates (all, any, map, …), refused as unknown names.
		w.fail("%s() is not available in an expression", n.Name)
	case *ast.VariableDeclaratorNode:
		if strings.HasPrefix(n.Name, "_") || strings.HasPrefix(n.Name, "$") {
			w.fail("%q is not a name an expression may use", n.Name)
			return
		}
		w.node(&n.Value)
		w.locals = append(w.locals, n.Name)
		w.node(&n.Expr)
		w.locals = w.locals[:len(w.locals)-1]
	default:
		for _, c := range w.children(n) {
			w.node(c)
		}
	}
}

// children are the nodes an operator, a conditional, a sequence or an array
// holds; a literal holds none; anything else is refused.
func (w *rewriter) children(n ast.Node) []*ast.Node {
	switch n := n.(type) {
	case *ast.UnaryNode:
		return []*ast.Node{&n.Node}
	case *ast.BinaryNode:
		return []*ast.Node{&n.Left, &n.Right}
	case *ast.ChainNode:
		return []*ast.Node{&n.Node}
	case *ast.ConditionalNode:
		return []*ast.Node{&n.Cond, &n.Exp1, &n.Exp2}
	case *ast.SequenceNode:
		return nodePtrs(n.Nodes)
	case *ast.ArrayNode:
		return nodePtrs(n.Nodes)
	case *ast.NilNode, *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.StringNode, *ast.ConstantNode:
		return nil
	}
	w.fail("this kind of expression (%T) is not available", n)
	return nil
}

func nodePtrs(nodes []ast.Node) []*ast.Node {
	out := make([]*ast.Node, len(nodes))
	for i := range nodes {
		out[i] = &nodes[i]
	}
	return out
}

func (w *rewriter) callNode(np *ast.Node, n *ast.CallNode) {
	callee, ok := n.Callee.(*ast.IdentifierNode)
	if !ok {
		w.fail("only the listed functions can be called")
		return
	}
	name := callee.Value
	if strings.HasPrefix(name, "_") || strings.HasPrefix(name, "$") {
		w.fail("%q is not a function an expression may call", name)
		return
	}
	args := n.Arguments
	switch {
	case name == "tag":
		if id, ok := w.tagCall(n); ok {
			*np = call("__v", intNode(id))
		}
		return
	case (name == "min" || name == "max") && len(args) == 2 && isString(args[1]):
		id, ok := w.tagRef(args[0], name)
		if !ok {
			return
		}
		d, ok := w.duration(args[1], name)
		if !ok {
			return
		}
		w.window(id, d)
		*np = call("__w"+name, intNode(id), intNode(int(d/time.Millisecond)))
		return
	case tagFunctions[name]:
		w.tagFunction(np, name, args)
		return
	case mathFunctions[name]:
		for i := range args {
			w.node(&args[i])
		}
		return
	}
	w.fail("unknown function %s()", name)
}

func (w *rewriter) tagFunction(np *ast.Node, name string, args []ast.Node) {
	switch name {
	case "quality", "good", "age":
		if len(args) != 1 {
			w.fail("%s() takes one tag", name)
			return
		}
		id, ok := w.tagRef(args[0], name)
		if !ok {
			return
		}
		*np = call("__"+name, intNode(id))
		return
	}
	if name == "counter_delta" {
		if len(args) != 2 && len(args) != 3 {
			w.fail("counter_delta() takes a tag, a window and optionally the counter's largest value")
			return
		}
	} else if len(args) != 2 {
		w.fail("%s() takes 2 arguments: a tag and a window, like %s(power, \"15m\")", name, name)
		return
	}
	id, ok := w.tagRef(args[0], name)
	if !ok {
		return
	}
	d, ok := w.duration(args[1], name)
	if !ok {
		return
	}
	w.window(id, d)
	out := []ast.Node{intNode(id), intNode(int(d / time.Millisecond))}
	if name == "counter_delta" {
		max := 0.0
		if len(args) == 3 {
			arg, sign := args[2], 1.0
			if u, ok := arg.(*ast.UnaryNode); ok && u.Operator == "-" {
				arg, sign = u.Node, -1
			}
			switch m := arg.(type) {
			case *ast.IntegerNode:
				max = sign * float64(m.Value)
			case *ast.FloatNode:
				max = sign * m.Value
			default:
				w.fail("counter_delta(): the counter's largest value is a number, like 65535")
				return
			}
			if max <= 0 {
				w.fail("counter_delta(): the counter's largest value must be positive")
				return
			}
		}
		out = append(out, &ast.FloatNode{Value: max})
		if max > 0 {
			w.prog.Counters[id] = append(w.prog.Counters[id], max)
		}
	}
	*np = call("__"+name, out...)
}

func isString(n ast.Node) bool { _, ok := n.(*ast.StringNode); return ok }

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// ErrUnknownTag is what a Resolver answers for a name that is no tag.
var ErrUnknownTag = errors.New("unknown tag")

// ---- functions ----------------------------------------------------------------

var mathFunctions = map[string]bool{
	"abs": true, "ceil": true, "floor": true, "round": true, "sqrt": true, "pow": true, "exp": true,
	"log": true, "log10": true, "min": true, "max": true, "clamp": true, "sign": true,
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

// options are the expr configuration of one program: no builtins, the
// functions below bound to this program's runtime.
func (p *Program) options() []expr.Option {
	rt := p.rt
	f1 := func(fn func(float64) float64) func(...any) (any, error) {
		return func(a ...any) (any, error) { return fn(num(a[0])), nil }
	}
	num1 := []any{new(func(float64) float64)}
	opts := []expr.Option{
		expr.Env(map[string]any{}),
		expr.DisableAllBuiltins(),
		expr.MaxNodes(MaxNodes),
		expr.Function("abs", f1(math.Abs), num1...),
		expr.Function("ceil", f1(math.Ceil), num1...),
		expr.Function("floor", f1(math.Floor), num1...),
		expr.Function("sqrt", f1(math.Sqrt), num1...),
		expr.Function("exp", f1(math.Exp), num1...),
		expr.Function("log", f1(math.Log), num1...),
		expr.Function("log10", f1(math.Log10), num1...),
		expr.Function("sign", f1(func(x float64) float64 {
			switch {
			case x > 0:
				return 1
			case x < 0:
				return -1
			}
			return 0
		}), num1...),
		expr.Function("round", func(a ...any) (any, error) {
			if len(a) == 2 {
				m := math.Pow(10, math.Round(num(a[1])))
				return math.Round(num(a[0])*m) / m, nil
			}
			return math.Round(num(a[0])), nil
		}, new(func(float64) float64), new(func(float64, float64) float64)),
		expr.Function("pow", func(a ...any) (any, error) { return math.Pow(num(a[0]), num(a[1])), nil },
			new(func(float64, float64) float64)),
		expr.Function("clamp", func(a ...any) (any, error) {
			return math.Min(math.Max(num(a[0]), num(a[1])), num(a[2])), nil
		}, new(func(float64, float64, float64) float64)),
		expr.Function("min", func(a ...any) (any, error) {
			if len(a) == 0 {
				return nil, errors.New("min() of nothing")
			}
			m := num(a[0])
			for _, x := range a[1:] {
				m = math.Min(m, num(x))
			}
			return m, nil
		}, new(func(...float64) float64)),
		expr.Function("max", func(a ...any) (any, error) {
			if len(a) == 0 {
				return nil, errors.New("max() of nothing")
			}
			m := num(a[0])
			for _, x := range a[1:] {
				m = math.Max(m, num(x))
			}
			return m, nil
		}, new(func(...float64) float64)),

		// Tags: the value, by id.
		expr.Function("__v", func(a ...any) (any, error) {
			id := a[0].(int)
			s, ok := rt.src.Current(id)
			if !ok {
				rt.taint(Bad)
				if rt.missing == 0 {
					rt.missing = id
				}
				return 0.0, nil
			}
			rt.taint(s.Q)
			return s.V, nil
		}, new(func(int) float64)),
		expr.Function("__quality", func(a ...any) (any, error) {
			s, ok := rt.src.Current(a[0].(int))
			if !ok {
				return Bad, nil
			}
			return s.Q, nil
		}, new(func(int) int)),
		expr.Function("__good", func(a ...any) (any, error) {
			s, ok := rt.src.Current(a[0].(int))
			return ok && s.Q == Good, nil
		}, new(func(int) bool)),
		expr.Function("__age", func(a ...any) (any, error) {
			s, ok := rt.src.Current(a[0].(int))
			if !ok {
				return math.MaxFloat64, nil
			}
			return float64(rt.now-s.Ts) / 1000, nil
		}, new(func(int) float64)),
	}
	window := func(name string, id, ms int, top float64, of func(*Figures) (float64, int, bool)) float64 {
		f := measure(rt.src, id, rt.now-int64(ms), rt.now, top)
		v, q, ok := of(&f)
		rt.taint(q)
		if !ok && rt.errMsg == "" {
			rt.errMsg = fmt.Sprintf("%s(): tag %d has no good value in the window", name, id)
		}
		return v
	}
	win := func(name string, of func(*Figures) (float64, int, bool)) expr.Option {
		return expr.Function("__"+name, func(a ...any) (any, error) {
			return window(name, a[0].(int), a[1].(int), 0, of), nil
		}, new(func(int, int) float64))
	}
	opts = append(opts,
		win("delta", (*Figures).Delta),
		win("avg", (*Figures).Avg),
		win("wmin", (*Figures).Min),
		win("wmax", (*Figures).Max),
		win("integral", (*Figures).Integral),
		expr.Function("__counter_delta", func(a ...any) (any, error) {
			return window("counter_delta", a[0].(int), a[1].(int), num(a[2]), (*Figures).Counter), nil
		}, new(func(int, int, float64) float64)),
	)
	return opts
}
