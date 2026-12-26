package cmd

// Code mode: the whole OpenEdge catalog behind two tools.
//
// One tool per operation costs the model the definitions of all of them before
// it does anything (about 300 tools, tens of thousands of tokens), and every
// intermediate result passes through its context. In code mode the server
// offers two tools instead:
//
//   - search finds operations in the catalog, by keywords or with JavaScript
//     run over it, and answers only what matched;
//   - execute runs JavaScript that calls operations with openedge.call and
//     returns only what the script returns: the filtering, joining and
//     counting happen here, not in the model's context.
//
// The script runs in goja, a JavaScript interpreter written in Go, inside this
// process: no file system, no network, no require, no timers. The only way out
// is openedge.call, which goes through executeTool like any other tool call,
// with the caller's own credential and organization, so every check the core
// API makes still applies and an agent still cannot sign.
//
// execute is read-only unless the server is started with --code-allow-writes:
// inside one script the client cannot see, or ask the user to confirm, each
// call, so an operation that changes the plant is refused by default. "Read-
// only" is the tool's readOnlyHint (annotateTool), the same one the client sees
// in tools mode.
//
// See https://blog.cloudflare.com/code-mode-mcp/ and
// https://www.anthropic.com/engineering/code-execution-with-mcp.

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

const (
	mcpModeTools = "tools"
	mcpModeCode  = "code"
	mcpModeAll   = "all"

	codeToolSearch  = "search"
	codeToolExecute = "execute"
)

var (
	flagMCPMode            string
	flagMCPCodeAllowWrites bool
	flagMCPMaxOutput       int
)

// Limits of one execute. A script is a few calls and some arithmetic; anything
// past these is a loop gone wrong, against a live plant's API.
var (
	codeTimeout  = 60 * time.Second
	codeMaxCalls = 100
)

func init() {
	mcpCmd.Flags().StringVar(&flagMCPMode, "mode", "",
		"which tools to offer: tools (one per operation), code (search + execute), all "+
			"(env OPENEDGE_MCP_MODE; default code)")
	mcpCmd.Flags().BoolVar(&flagMCPCodeAllowWrites, "code-allow-writes", false,
		"let execute call operations that change the plant (env OPENEDGE_MCP_CODE_ALLOW_WRITES=true); "+
			"off by default, because the client cannot confirm the calls made inside a script")
	mcpCmd.Flags().IntVar(&flagMCPMaxOutput, "max-output", 0,
		"largest tool result in bytes before it is cut (env OPENEDGE_MCP_MAX_OUTPUT; default 100000)")
}

// mcpModeSettings reads the mode, the write switch and the output cap from
// flags, falling back to the environment. An unknown mode is refused rather
// than guessed: a typo must not silently hand an agent every tool.
func mcpModeSettings() (mode string, allowWrites bool, err error) {
	mode = flagMCPMode
	if mode == "" {
		mode = os.Getenv("OPENEDGE_MCP_MODE")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		// Code mode by default: about 650 tokens of tool definitions instead
		// of about 50,000. --mode tools brings back one tool per operation.
		mode = mcpModeCode
	}
	switch mode {
	case mcpModeTools, mcpModeCode, mcpModeAll:
	default:
		return "", false, fmt.Errorf("unknown MCP mode %q: use tools, code or all", mode)
	}
	allowWrites = flagMCPCodeAllowWrites
	if !allowWrites {
		allowWrites, _ = strconv.ParseBool(os.Getenv("OPENEDGE_MCP_CODE_ALLOW_WRITES"))
	}
	max := flagMCPMaxOutput
	if max == 0 {
		max, _ = strconv.Atoi(os.Getenv("OPENEDGE_MCP_MAX_OUTPUT"))
	}
	if max > 0 {
		mcpMaxOutputBytes = max
	}
	return mode, allowWrites, nil
}

func (s *mcpServer) offersCodeMode() bool {
	return s.mode == mcpModeCode || s.mode == mcpModeAll
}

// codeModeTools are the two tools of code mode. Their descriptions are the
// whole manual the model gets, so they say exactly what the script sees.
func codeModeTools(allowWrites bool) []mcpTool {
	t, f := true, false
	writes := "Only read operations (readOnly: true in search) are allowed: any other call throws. " +
		"To change the plant, ask the user to do it in the OpenEdge UI or on a server started with --code-allow-writes."
	execAnn := &mcpToolAnnotations{Title: "Run a script against OpenEdge", ReadOnlyHint: &t, OpenWorldHint: &t}
	if allowWrites {
		writes = "Read and write operations are allowed: a write changes the live plant, so confirm with the user " +
			"before a script that writes, and say which writes it will make."
		execAnn = &mcpToolAnnotations{Title: "Run a script against OpenEdge", DestructiveHint: &t, IdempotentHint: &f, OpenWorldHint: &t}
	}
	return []mcpTool{
		{
			Name: codeToolSearch,
			Description: "Find OpenEdge operations (about 300: tags, alarms, history, gateways, MES, CMMS, energy, " +
				"compliance, OT security...) to call from execute. Give query (keywords, English, e.g. \"tag history\", " +
				"\"open work orders\") for the best matches with their arguments, or names for full definitions, or code: " +
				"a JavaScript function body or arrow function that receives catalog, an array of {name, description, " +
				"inputSchema, readOnly, destructive}, and returns what you want to see " +
				"(e.g. `catalog.filter(t => t.name.startsWith('list_')).map(t => t.name)`).",
			InputSchema: jsonSchema(map[string]interface{}{
				"query": propStr("Keywords to match against operation names and descriptions"),
				"names": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"},
					"description": "Exact operation names: answers their full definitions"},
				"code":  propStr("JavaScript run over the catalog; its return value is the answer"),
				"limit": propInt("Most matches for query (default 15)"),
			}),
			Annotations: &mcpToolAnnotations{Title: "Search OpenEdge operations", ReadOnlyHint: &t, IdempotentHint: &t, OpenWorldHint: &f},
		},
		{
			Name: codeToolExecute,
			Description: "Run JavaScript against the OpenEdge API and return only what the script returns. " +
				"openedge.call(name, args) runs one operation found with search and returns its parsed JSON " +
				"(or text); it is synchronous (await is allowed, not needed) and throws an Error on failure. " +
				"console.log output is returned too. The code is a script whose last expression is the result, " +
				"or a function (sync or async) that is called. Filter, join and aggregate in the script and return " +
				"a small result: that is the point. No network, files or timers; at most " + strconv.Itoa(codeMaxCalls) +
				" calls and " + codeTimeout.String() + " per run. " + writes +
				" Example: `const a = openedge.call('list_active_alarms', {}); " +
				"a.filter(x => x.severity === 'critical').map(x => ({tag: x.tag_name, since: x.triggered_at}))`",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"code":   propStr("The JavaScript to run"),
				"org_id": propInt(orgArgHelp + "; applies to every call that does not pass its own"),
			}, []string{"code"}),
			Annotations: execAnn,
		},
	}
}

// ---- search --------------------------------------------------------------------

func isReadOnlyTool(t mcpTool) bool {
	return t.Annotations != nil && t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
}

func isDestructiveTool(t mcpTool) bool {
	return t.Annotations != nil && t.Annotations.DestructiveHint != nil && *t.Annotations.DestructiveHint
}

// toolSummary is a search match: enough to call the operation, without the
// org_id every tool takes (the instructions say it once).
func toolSummary(t mcpTool) map[string]interface{} {
	out := map[string]interface{}{
		"name":        t.Name,
		"description": t.Description,
		"readOnly":    isReadOnlyTool(t),
	}
	schema, _ := t.InputSchema.(map[string]interface{})
	props, _ := schema["properties"].(map[string]interface{})
	required := map[string]bool{}
	switch r := schema["required"].(type) {
	case []string:
		for _, n := range r {
			required[n] = true
		}
	case []interface{}:
		for _, n := range r {
			if s, ok := n.(string); ok {
				required[s] = true
			}
		}
	}
	args := map[string]string{}
	for name, p := range props {
		if name == "org_id" {
			continue
		}
		pm, _ := p.(map[string]interface{})
		typ, _ := pm["type"].(string)
		if several, ok := pm["type"].([]string); ok {
			typ = strings.Join(several, " or ")
		}
		if typ == "" {
			typ = "any"
		}
		if required[name] {
			typ += ", required"
		}
		desc, _ := pm["description"].(string)
		if desc != "" {
			typ += ": " + desc
		}
		args[name] = typ
	}
	if len(args) > 0 {
		out["args"] = args
	}
	return out
}

func (s *mcpServer) codeSearch(args map[string]interface{}) (string, error) {
	catalog := s.codeCatalog()
	if code := strArg(args, "code"); strings.TrimSpace(code) != "" {
		list := make([]interface{}, 0, len(catalog))
		for _, t := range catalog {
			list = append(list, map[string]interface{}{
				"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema,
				"readOnly": isReadOnlyTool(t), "destructive": isDestructiveTool(t),
			})
		}
		// Through JSON, so the script sees plain JS objects and arrays.
		var plain interface{}
		data, _ := json.Marshal(list)
		_ = json.Unmarshal(data, &plain)
		res, err := runCodeScript(code, map[string]interface{}{"catalog": plain}, nil)
		if err != nil {
			return "", err
		}
		return res.render()
	}

	if names, ok := args["names"].([]interface{}); ok && len(names) > 0 {
		var out []mcpTool
		var missing []string
		for _, n := range names {
			name, _ := n.(string)
			if t, ok := classicTool(name); ok {
				out = append(out, t)
			} else {
				missing = append(missing, name)
			}
		}
		if len(out) == 0 {
			return "", fmt.Errorf("no operation named %s: search by query first", strings.Join(missing, ", "))
		}
		data, _ := json.Marshal(out)
		return string(data), nil
	}

	terms := searchTerms(strArg(args, "query"))
	if len(terms) == 0 {
		return "", fmt.Errorf("give query (keywords), names or code")
	}
	limit := intArg(args, "limit")
	if limit <= 0 {
		limit = 15
	}
	type hit struct {
		t     mcpTool
		score int
	}
	var hits []hit
	for _, t := range catalog {
		if score := searchScore(t, terms); score > 0 {
			hits = append(hits, hit{t, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]map[string]interface{}, 0, len(hits))
	for _, h := range hits {
		out = append(out, toolSummary(h.t))
	}
	data, _ := json.Marshal(map[string]interface{}{"matches": out, "readOnlyExecute": !s.codeAllowWrites})
	return string(data), nil
}

// fillers are the words of a question that say nothing of the operation: they
// are part of half the descriptions.
var fillers = map[string]bool{"a": true, "an": true, "the": true, "of": true, "for": true, "in": true, "on": true, "to": true, "and": true,
	"or": true, "all": true, "with": true, "by": true, "how": true, "what": true, "which": true, "is": true, "are": true, "my": true}

func searchTerms(query string) []string {
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return strings.ContainsRune(" _,-?.:;'\"/", r) })
	terms := make([]string, 0, len(words))
	for _, w := range words {
		if !fillers[w] {
			terms = append(terms, w)
		}
	}
	return terms
}

// searchScore: a word in the name counts more than one in the description,
// and operations with every word come first.
func searchScore(t mcpTool, terms []string) int {
	name, desc := strings.ToLower(t.Name), strings.ToLower(t.Description)
	score := 0
	for _, term := range terms {
		stem := strings.TrimSuffix(term, "s") // "alarms" finds "alarm"
		if len(stem) < 3 {
			stem = term
		}
		hit := 0
		if strings.Contains(name, stem) {
			hit += 5
		}
		if strings.Contains(desc, stem) {
			hit++
		}
		if hit > 0 {
			score += 10 + hit
		}
	}
	return score
}

// codeCatalog is what execute can reach: the classic catalog.
func (s *mcpServer) codeCatalog() []mcpTool {
	return classicTools()
}

// ---- execute -------------------------------------------------------------------

func (s *mcpServer) codeExecute(args map[string]interface{}) (string, error) {
	code := strArg(args, "code")
	if strings.TrimSpace(code) == "" {
		return "", fmt.Errorf("code is required")
	}
	defaultOrg := intArg(args, "org_id")
	calls := 0
	// The operations answer to the script: their results may be larger than
	// what a model is given.
	script := *s
	script.inScript = true

	call := func(name string, callArgs map[string]interface{}) (interface{}, error) {
		calls++
		if calls > codeMaxCalls {
			return nil, fmt.Errorf("more than %d calls in one execute: aggregate on the server side or split the work", codeMaxCalls)
		}
		t, ok := classicTool(name)
		if !ok {
			return nil, fmt.Errorf("unknown operation %q: find it with search", name)
		}
		if !isReadOnlyTool(t) && !s.codeAllowWrites {
			return nil, fmt.Errorf("%s changes the plant and execute is read-only on this server: "+
				"ask the user to make the change, or to start the server with --code-allow-writes", name)
		}
		if callArgs == nil {
			callArgs = map[string]interface{}{}
		}
		if _, has := callArgs["org_id"]; !has && defaultOrg > 0 {
			callArgs["org_id"] = float64(defaultOrg)
		}
		out, err := script.executeTool(name, callArgs)
		if err != nil {
			if api.Unauthorized(err) {
				s.upstreamUnauthorized = true
			}
			return nil, fmt.Errorf("%s: %v", name, err)
		}
		var v interface{}
		if json.Unmarshal([]byte(out), &v) == nil {
			return v, nil
		}
		return out, nil
	}

	res, err := runCodeScript(code, nil, call)
	if err != nil {
		return "", err
	}
	res.calls = calls
	return res.render()
}

// codeResult is what a script produced: its value and what it logged.
type codeResult struct {
	value interface{}
	logs  []string
	calls int
}

func (r codeResult) render() (string, error) {
	if len(r.logs) == 0 {
		if s, ok := r.value.(string); ok {
			return s, nil
		}
		data, err := json.Marshal(r.value)
		if err != nil {
			return "", fmt.Errorf("the script's result is not JSON: %v", err)
		}
		return string(data), nil
	}
	data, err := json.Marshal(map[string]interface{}{"result": r.value, "logs": r.logs})
	if err != nil {
		return "", fmt.Errorf("the script's result is not JSON: %v", err)
	}
	return string(data), nil
}

// runCodeScript runs code with the given globals and, when call is given, an
// openedge object whose call method reaches the API. The code is either a
// script whose completion value is the result, or a function expression that
// is called (with the globals as its argument, for search's catalog). A
// promise is settled before its value is read.
func runCodeScript(code string, globals map[string]interface{},
	call func(name string, args map[string]interface{}) (interface{}, error)) (codeResult, error) {

	vm := goja.New()
	var res codeResult

	logFn := func(fc goja.FunctionCall) goja.Value {
		parts := make([]string, 0, len(fc.Arguments))
		for _, a := range fc.Arguments {
			if s, ok := a.Export().(string); ok {
				parts = append(parts, s)
				continue
			}
			data, err := json.Marshal(a.Export())
			if err != nil {
				parts = append(parts, a.String())
				continue
			}
			parts = append(parts, string(data))
		}
		if len(res.logs) < 200 {
			res.logs = append(res.logs, strings.Join(parts, " "))
		}
		return goja.Undefined()
	}
	console := vm.NewObject()
	for _, k := range []string{"log", "info", "warn", "error"} {
		_ = console.Set(k, logFn)
	}
	_ = vm.Set("console", console)

	var firstArg goja.Value = goja.Undefined()
	for k, v := range globals {
		_ = vm.Set(k, v)
		firstArg = vm.Get(k)
	}

	if call != nil {
		oe := vm.NewObject()
		_ = oe.Set("call", func(fc goja.FunctionCall) goja.Value {
			name := fc.Argument(0).String()
			var args map[string]interface{}
			if a := fc.Argument(1); !goja.IsUndefined(a) && !goja.IsNull(a) {
				// Through JSON: numbers arrive as float64, like the
				// arguments of an ordinary tools/call.
				data, err := json.Marshal(a.Export())
				if err == nil {
					err = json.Unmarshal(data, &args)
				}
				if err != nil {
					panic(vm.NewTypeError("openedge.call: args must be an object"))
				}
			}
			v, err := call(name, args)
			if err != nil {
				// A plain JS Error, which the script can catch and read.
				ctor, _ := goja.AssertConstructor(vm.Get("Error"))
				obj, cerr := ctor(nil, vm.ToValue(err.Error()))
				if cerr != nil {
					panic(vm.NewGoError(err))
				}
				panic(obj)
			}
			return vm.ToValue(v)
		})
		_ = vm.Set("openedge", oe)
	}

	timer := time.AfterFunc(codeTimeout, func() { vm.Interrupt("time limit exceeded") })
	defer timer.Stop()

	// Compile before running anything, so a script is never run twice. A
	// function body is not a script (a top-level return or await is a syntax
	// error there): compile it as the body of an async function instead, and
	// report the original error if that does not parse either.
	prog, err := goja.Compile("script.js", code, false)
	if err != nil {
		wrapped, werr := goja.Compile("script.js", "(async function(){\n"+code+"\n})", false)
		if werr != nil {
			return res, scriptError(err)
		}
		prog = wrapped
	}
	v, err := vm.RunProgram(prog)
	if err != nil {
		return res, scriptError(err)
	}
	if fn, ok := goja.AssertFunction(v); ok {
		v, err = fn(goja.Undefined(), firstArg)
		if err != nil {
			return res, scriptError(err)
		}
	}
	if p, ok := v.Export().(*goja.Promise); ok {
		switch p.State() {
		case goja.PromiseStateFulfilled:
			v = p.Result()
		case goja.PromiseStateRejected:
			return res, fmt.Errorf("script failed: %s", p.Result().String())
		default:
			return res, fmt.Errorf("script failed: its promise never settled (there are no timers here)")
		}
	}
	if v != nil && !goja.IsUndefined(v) {
		res.value = v.Export()
	}
	return res, nil
}

func scriptError(err error) error {
	if ie, ok := err.(*goja.InterruptedError); ok {
		return fmt.Errorf("script stopped: %v", ie.Value())
	}
	if ex, ok := err.(*goja.Exception); ok {
		// The thrown value ("Error: message"), without the stack trace.
		return fmt.Errorf("script failed: %s", ex.Value().String())
	}
	return fmt.Errorf("script failed: %v", err)
}
