package plantscope

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// contextKey is where the Guard leaves the Scope for the handlers.
const contextKey = "plant_scope"

// reloadKey is where it leaves the way to read the limits again.
const reloadKey = "plant_scope_reload"

// Refused is the error code of what a limited account may not do; the web
// application and the command line key on it.
const Refused = "plant_scope"

// maxBody is how much of a JSON body the Guard reads. Larger ones are files,
// which come as multipart forms.
const maxBody = 32 << 20

// From returns the limits of the account making the request: nil when it has
// none, or when the Guard did not run (tests of a single handler).
func From(c *gin.Context) *Scope {
	v, _ := c.Get(contextKey)
	s, _ := v.(*Scope)
	return s
}

// Reloader reads the limits of the account making this request again, later:
// for a connection that stays open.
func Reloader(c *gin.Context) func(context.Context) (*Scope, error) {
	if v, ok := c.Get(reloadKey); ok {
		if f, ok := v.(func(context.Context) (*Scope, error)); ok {
			return f
		}
	}
	return func(context.Context) (*Scope, error) { return From(c), nil }
}

// With sets the limits a handler will find with From. For tests, and for
// whoever calls a handler without going through the router.
func With(c *gin.Context, s *Scope) { c.Set(contextKey, s) }

// Guard returns the handler middleware.RequireAuth runs once the account is
// known (middleware.PlantGuard). userID reads it from the request.
func Guard(db DB, userID func(*gin.Context) (int, bool)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, done := c.Get(contextKey); done {
			c.Next()
			return
		}
		id, ok := userID(c)
		if !ok {
			c.Next()
			return
		}
		s, err := Load(c.Request.Context(), db, id)
		if err != nil {
			log.Printf("[plantscope] reading the limits of user %d: %v", id, err)
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "the account's limits cannot be read now, try again"})
			return
		}
		c.Set(contextKey, s)
		c.Set(reloadKey, func(ctx context.Context) (*Scope, error) { return Load(ctx, db, id) })
		if !s.Limited() {
			c.Next()
			return
		}
		s.guard(c)
	}
}

// RefuseWhole answers what the Guard answers to a limited account that asks
// about the whole organization, for a handler that finds it out by itself.
func RefuseWhole(c *gin.Context) { refuse(c, msgWhole) }

// RefuseOutside answers that a request is about points elsewhere, for a handler
// that learns it by itself.
func RefuseOutside(c *gin.Context) { refuse(c, msgOutside) }

func refuse(c *gin.Context, msg string) {
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": msg, "code": Refused, "whole_organization": msg == msgWhole})
}

const (
	msgWhole   = "Forbidden: this account is limited to some sites or areas, and this covers the whole organization"
	msgOutside = "Forbidden: this touches points outside the sites and areas of this account"
)

func (s *Scope) guard(c *gin.Context) {
	rule, ok := Rule(c.Request.Method, c.FullPath())
	if !ok || rule.Access == Whole {
		refuse(c, msgWhole)
		return
	}
	if !s.narrowed(c, rule) {
		refuse(c, msgWhole)
		return
	}
	ctx := c.Request.Context()
	named, inBody := newRefs(), newRefs()
	err := s.readRequest(c, rule, named, inBody)
	var out *refs
	if err == nil {
		// What the address names and is not the account's does not exist for
		// it, as another organization's does not.
		if out, err = s.outside(ctx, named, false); err == nil && !out.empty() {
			// Everything it names, that is: a recipe that writes here and
			// there exists, and saying it does not would mislead.
			if named.within(out) {
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not found"})
				return
			}
			refuse(c, msgOutside)
			return
		}
	}
	if err == nil {
		out, err = s.outside(ctx, inBody, false)
	}
	switch {
	case errors.Is(err, errTooLarge):
		c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request too large"})
		return
	case errors.Is(err, errRepeated), errors.Is(err, errUnreadable), errors.Is(err, errNotAnID):
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case err != nil:
		log.Printf("[plantscope] %s %s: %v", c.Request.Method, c.FullPath(), err)
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "the account's limits cannot be checked now, try again"})
		return
	case !out.empty():
		refuse(c, msgOutside)
		return
	}
	if rule.Raw {
		c.Next()
		return
	}
	s.answer(c, rule)
}

// narrowed checks the parameter a route needs to answer for a part only.
func (s *Scope) narrowed(c *gin.Context, rule *Route) bool {
	if rule.Needs == "" {
		return true
	}
	for _, p := range strings.Split(rule.Needs, "|") {
		id, err := addressID(c.Query(p))
		if err != nil || id <= 0 {
			continue
		}
		if k, isRef := refKey(p); isRef && k == Site && !s.full[id] {
			continue
		}
		return true
	}
	return false
}

// readRequest collects what the request names: named from the address (path
// and query, and the objects they point at), inBody from the body.
func (s *Scope) readRequest(c *gin.Context, rule *Route, named, inBody *refs) error {
	if err := s.readPath(c, rule, named); err != nil {
		return err
	}
	ctx := c.Request.Context()
	for key, values := range c.Request.URL.Query() {
		for _, v := range values {
			if k, ok := refKey(key); ok {
				if err := addList(named, k, v); err != nil {
					return err
				}
			}
			if table := rule.Query[key]; table != "" {
				if err := s.addNamed(ctx, rule, table, v, named); err != nil {
					return err
				}
			}
		}
	}
	doc, form, err := readBody(c)
	if err != nil {
		return err
	}
	w := walker{i3x: rule.I3X}
	for key, values := range form {
		for _, v := range values {
			if repeatsKey([]byte(v)) {
				return errRepeated
			}
			field := map[string]any{key: formValue(v)}
			w.collect(field, "", inBody)
			if err := s.addBodyObjects(ctx, rule, field, inBody); err != nil {
				return err
			}
		}
	}
	w.collect(doc, "", inBody)
	return s.addBodyObjects(ctx, rule, doc, inBody)
}

// readPath collects what the parameters of the path name.
func (s *Scope) readPath(c *gin.Context, rule *Route, named *refs) error {
	ctx := c.Request.Context()
	for _, p := range c.Params {
		if k, ok := refKey(p.Key); ok {
			if err := addList(named, k, p.Value); err != nil {
				return err
			}
		}
		if table := rule.Params[p.Key]; table != "" {
			of := newRefs()
			if err := s.addNamed(ctx, rule, table, p.Value, of); err != nil {
				return err
			}
			if rule.Partly && (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) {
				out, err := s.outside(ctx, of, false)
				if err != nil {
					return err
				}
				if !of.within(out) {
					continue // the answer is cut
				}
			}
			named.merge(of)
		}
	}
	return nil
}

// addBodyObjects adds the objects the fields of rule.Body name, at any depth:
// {"scope": {"event_id": 5}} acts on the alarm 5 as {"event_id": 5} does.
func (s *Scope) addBodyObjects(ctx context.Context, rule *Route, doc any, r *refs) error {
	if len(rule.Body) == 0 {
		return nil
	}
	var err error
	add := func(table string, v any) {
		if err != nil {
			return
		}
		if text, ok := v.(string); ok && rule.I3X {
			if k, id, isRef := parseI3X(text); isRef {
				r.add(k, id)
				return
			}
			_, v = splitI3X(text)
		}
		if id, ok := number(v); ok && id == int(int32(id)) {
			err = s.addObject(ctx, table, id, r)
		}
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			for key, val := range v {
				if table := rule.Body[fold(key)]; table != "" {
					eachScalar(val, func(e any) { add(table, e) })
					if m, ok := val.(map[string]any); ok { // {"units": {"filler": 12}}
						for _, e := range m {
							add(table, e)
						}
					}
				}
				walk(val)
			}
		}
	}
	walk(doc)
	return err
}

// addNamed adds the object of a table with the id in v, from the address. On
// the i3X interface the id says what it is of: "area-3" on a route that also
// takes "gw-7".
func (s *Scope) addNamed(ctx context.Context, rule *Route, table, v string, r *refs) error {
	if rule.I3X {
		prefix, rest := splitI3X(v)
		if k, ok := i3xKinds[prefix]; ok {
			return addList(r, k, rest)
		}
		v = rest
		if prefix == "org" {
			return nil // the answer is cut
		}
	}
	id, err := addressID(v)
	if err != nil || id == 0 || id != int(int32(id)) {
		return err // or the handler refuses it
	}
	return s.addObject(ctx, table, id, r)
}

// formValue reads a field of a form: a list ("3,4"), or a document.
func formValue(v string) any {
	if doc, err := decode(v); err == nil {
		switch doc.(type) {
		case map[string]any, []any:
			return doc
		}
	}
	var l []any
	for _, part := range strings.Split(v, ",") {
		l = append(l, part)
	}
	return l
}

func addList(r *refs, k Kind, v string) error {
	for _, part := range strings.Split(v, ",") {
		id, err := addressID(part)
		if err != nil {
			return err
		}
		r.add(k, id)
	}
	return nil
}

// addressID reads an id of the address: 0 when there is none. It takes only
// the one way of writing a number that everybody reads alike. A handler hands
// some of them to PostgreSQL as they are, and "2_1", "0x15" and "+21" are all
// the area 21 to it, and something else or nothing to others.
func addressID(v string) (int, error) {
	v = strings.TrimSpace(v)
	if !strings.ContainsAny(v, "0123456789") {
		return 0, nil // "", "all": nobody's
	}
	id, err := strconv.Atoi(v)
	if err != nil || strconv.Itoa(id) != v {
		return 0, errNotAnID
	}
	return id, nil
}

var (
	errTooLarge   = errors.New("request too large")
	errRepeated   = errors.New("the same field appears twice in an object of the request")
	errUnreadable = errors.New("the body of the request cannot be read")
	errNotAnID    = errors.New("an id is a number: digits only")
)

// readBody reads the body the way a handler will, whatever Content-Type the
// caller wrote on it, and puts it back. A body that is not JSON names nothing
// a handler could read as JSON. What the Guard could not read to its end, a
// handler must not read either: it is refused.
func readBody(c *gin.Context) (doc any, form url.Values, err error) {
	if c.Request.Body == nil || c.Request.Body == http.NoBody {
		return nil, nil, nil
	}
	ct, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if strings.HasPrefix(ct, "multipart/") {
		if perr := c.Request.ParseMultipartForm(maxBody); perr != nil {
			return nil, nil, errUnreadable
		}
		// The form is on the request. What follows its closing boundary is not
		// part of it, and nobody has looked at it.
		_ = c.Request.Body.Close()
		c.Request.Body = http.NoBody
		return nil, c.Request.PostForm, nil
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBody+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxBody {
		return nil, nil, errTooLarge
	}
	_ = c.Request.Body.Close()
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	if ct == "application/x-www-form-urlencoded" {
		form, _ = url.ParseQuery(string(raw))
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if derr := d.Decode(&doc); derr != nil {
		return nil, form, nil //nolint:nilerr // not JSON: the handler says so, if it wanted JSON
	}
	switch doc.(type) {
	case map[string]any, []any:
		// A second document after the first: one handler would read it, the
		// Guard and the others would not.
		if _, terr := d.Token(); !errors.Is(terr, io.EOF) {
			return nil, nil, errUnreadable
		}
	}
	if repeatsKey(raw) {
		return nil, nil, errRepeated
	}
	return doc, form, nil
}

// repeatsKey reports whether an object of a JSON document has the same key
// twice. The second one replaces the first in what was decoded above, and is
// merged with it in a handler's struct or map: what the first one names would
// reach the handler and not the Guard.
func repeatsKey(raw []byte) bool {
	type level struct {
		keys map[string]struct{} // nil in a list
		key  bool                // the next string is a key
	}
	var stack []level
	d := json.NewDecoder(bytes.NewReader(raw))
	for {
		t, err := d.Token()
		if err != nil {
			return false
		}
		if delim, ok := t.(json.Delim); ok && (delim == '}' || delim == ']') {
			stack = stack[:len(stack)-1]
		} else {
			if s, isKey := t.(string); isKey && len(stack) > 0 && stack[len(stack)-1].key {
				top := &stack[len(stack)-1]
				if _, twice := top.keys[s]; twice {
					return true
				}
				top.keys[s] = struct{}{}
				top.key = false
				continue
			}
			switch t {
			case json.Delim('{'):
				stack = append(stack, level{keys: map[string]struct{}{}, key: true})
				continue
			case json.Delim('['):
				stack = append(stack, level{})
				continue
			}
		}
		// A value ended: what comes next in an object is a key.
		if len(stack) == 0 {
			return false
		}
		if top := &stack[len(stack)-1]; top.keys != nil {
			top.key = true
		}
	}
}

// answer runs the handler and takes out of what it says what is not the
// account's.
func (s *Scope) answer(c *gin.Context, rule *Route) {
	rows := rule.Rows
	if c.FullPath() != rule.Path {
		rows = ""
	}
	w := &heldWriter{ResponseWriter: c.Writer, status: http.StatusOK, files: rule.Files}
	c.Writer = w
	func() {
		// Whatever happens to the handler, the writer goes back: who recovers
		// from a panic answers on it.
		defer func() { c.Writer = w.ResponseWriter }()
		c.Next()
	}()
	if w.passing {
		return
	}
	// What goes out may be shorter than what the handler announced.
	c.Writer.Header().Del("Content-Length")
	body, status := w.body.Bytes(), w.status
	if status < 300 && len(body) > 0 {
		if !w.json() {
			c.Writer.Header().Del("Content-Disposition")
			refuse(c, msgWhole)
			return
		}
		cut, kept, err := s.cut(c.Request.Context(), rule, rows, body)
		switch {
		case err != nil:
			log.Printf("[plantscope] %s %s: %v", c.Request.Method, c.FullPath(), err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "the account's limits cannot be checked now, try again"})
			return
		case !kept:
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		body = cut
	}
	c.Writer.WriteHeader(status)
	if len(body) == 0 {
		c.Writer.WriteHeaderNow()
		return
	}
	_, _ = c.Writer.Write(body)
}

// cut takes out of a JSON answer what is outside the scope. An answer with
// nothing to take out is passed on as it is, byte by byte.
func (s *Scope) cut(ctx context.Context, rule *Route, rows string, body []byte) (out []byte, kept bool, err error) {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var doc any
	if derr := d.Decode(&doc); derr != nil {
		return nil, false, derr
	}
	doc, whole, err := s.cutObjects(ctx, rule, rows, doc)
	if err != nil || doc == nil {
		return nil, false, err
	}
	w := walker{i3x: rule.I3X}
	named := newRefs()
	w.collect(doc, rows, named)
	outside, err := s.outside(ctx, named, true)
	if err != nil {
		return nil, false, err
	}
	if outside.empty() && whole {
		return body, true, nil
	}
	doc, kept = w.prune(doc, rows, outside)
	if !kept {
		return nil, false, nil
	}
	out, err = json.Marshal(doc)
	return out, true, err
}

// cutObjects takes out the objects that act on, or are about, nothing the
// account may see: rows that say no more than a name, which the references
// alone would leave there. whole is true when nothing was taken out; the
// document is nil when nothing is left.
func (s *Scope) cutObjects(ctx context.Context, rule *Route, rows string, doc any) (cut any, whole bool, err error) {
	if _, plant := plantTables[rows]; plant {
		rows = "" // the references find them
	}
	if rows == "" && len(rule.Refs) == 0 {
		return doc, true, nil
	}
	found := map[string]map[int]struct{}{}
	objects{rows: rows, refs: rule.Refs, at: func(table string, id int) bool {
		if found[table] == nil {
			found[table] = map[int]struct{}{}
		}
		found[table][id] = struct{}{}
		return true
	}}.walk(doc, rows)
	gone := map[string]map[int]bool{}
	for table, ids := range found {
		if gone[table], err = s.elsewhere(ctx, table, ids); err != nil {
			return nil, false, err
		}
	}
	whole = true
	cut, kept := objects{rows: rows, refs: rule.Refs, at: func(table string, id int) bool {
		if gone[table][id] {
			whole = false
			return false
		}
		return true
	}}.walk(doc, rows)
	if !kept {
		return nil, false, nil
	}
	return cut, whole, nil
}

// Elsewhere picks, among the rows of a table of the Documents, those that are
// not the account's: for a handler whose answer calls them by another name than
// their id.
func (s *Scope) Elsewhere(ctx context.Context, table string, ids ...int) (map[int]bool, error) {
	if s == nil || len(ids) == 0 {
		return nil, nil
	}
	m := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		m[id] = struct{}{}
	}
	return s.elsewhere(ctx, table, m)
}

// elsewhere picks, among the rows of a table, those that name something and
// nothing of the account's.
func (s *Scope) elsewhere(ctx context.Context, table string, ids map[int]struct{}) (map[int]bool, error) {
	list := make([]int64, 0, len(ids))
	for id := range ids {
		if id == int(int32(id)) {
			list = append(list, int64(id))
		}
	}
	of, err := s.read(ctx, table, list)
	if err != nil {
		return nil, err
	}
	all := newRefs()
	for _, r := range of {
		all.merge(r)
	}
	outside, err := s.outside(ctx, all, true)
	if err != nil {
		return nil, err
	}
	gone := map[int]bool{}
	for id, r := range of {
		if r.within(outside) {
			gone[id] = true
		}
	}
	return gone, nil
}

// heldWriter keeps the answer back until it has been looked at. A file passes
// as it is written, on the routes that give files.
type heldWriter struct {
	gin.ResponseWriter
	files   bool
	passing bool
	wrote   bool
	status  int
	body    bytes.Buffer
}

func (w *heldWriter) json() bool {
	ct, _, _ := mime.ParseMediaType(w.Header().Get("Content-Type"))
	return ct == "application/json" || strings.HasSuffix(ct, "+json")
}

// decide is called when the headers are final: a file goes straight through.
func (w *heldWriter) decide() {
	if w.wrote {
		return
	}
	w.wrote = true
	if w.files && w.Header().Get("Content-Type") != "" && !w.json() {
		w.passing = true
		w.ResponseWriter.WriteHeader(w.status)
	}
}

func (w *heldWriter) WriteHeader(code int) {
	if !w.wrote && code > 0 {
		w.status = code
	}
}

func (w *heldWriter) WriteHeaderNow() {
	w.decide()
	if w.passing {
		w.ResponseWriter.WriteHeaderNow()
	}
}

func (w *heldWriter) Write(b []byte) (int, error) {
	w.decide()
	if w.passing {
		return w.ResponseWriter.Write(b)
	}
	return w.body.Write(b)
}

func (w *heldWriter) WriteString(s string) (int, error) {
	w.decide()
	if w.passing {
		return w.ResponseWriter.WriteString(s)
	}
	return w.body.WriteString(s)
}

func (w *heldWriter) Status() int { return w.status }

func (w *heldWriter) Size() int {
	if w.passing {
		return w.ResponseWriter.Size()
	}
	if !w.wrote {
		return -1
	}
	return w.body.Len()
}

func (w *heldWriter) Written() bool { return w.wrote }

func (w *heldWriter) Flush() {
	if w.passing {
		w.ResponseWriter.Flush()
	}
}

// Hijack takes the connection away from HTTP: only a Raw route may, and it
// does not get this writer.
func (w *heldWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("plantscope: this route cannot take over the connection of a limited account")
}
