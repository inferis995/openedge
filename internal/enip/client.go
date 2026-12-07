package enip

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/danomagnum/gologix"
)

// Client talks to one controller or adapter over a CIP connection (Forward
// Open, connected explicit messaging): reads batched into Multiple Service
// Packets, writes, generic attributes, the tag list. Not safe for
// concurrent use: the driver holds a lock.
type Client struct {
	cfg GatewayConfig
	plc *gologix.Client

	mu    sync.Mutex
	types map[string]Type // the type each symbol answered with, for writes
}

// NewClient prepares a client; it connects on first use.
func NewClient(cfg *GatewayConfig) *Client {
	return &Client{cfg: *cfg, types: map[string]Type{}}
}

// quiet drops gologix's log lines: the driver logs what matters.
type quiet struct{}

func (quiet) Debug(string, ...any) {}
func (quiet) Error(string, ...any) {}
func (quiet) Warn(string, ...any)  {}
func (quiet) Info(string, ...any)  {}
func (c *Client) conn() (*gologix.Client, error) {
	if c.plc != nil && c.plc.Connected() {
		return c.plc, nil
	}
	if c.plc != nil {
		_ = c.plc.Disconnect()
		c.plc = nil
	}
	plc := gologix.NewClient(c.cfg.Address())
	plc.Controller.Port = uint(c.cfg.Port)
	path, err := gologix.ParsePath(c.cfg.Path)
	if err != nil {
		return nil, fmt.Errorf("path %q: %w", c.cfg.Path, err)
	}
	plc.Controller.Path = path
	plc.SocketTimeout = c.cfg.Timeout
	plc.AutoConnect = false
	plc.KeepAliveAutoStart = false
	plc.Logger = quiet{}
	if err := plc.Connect(); err != nil {
		return nil, err
	}
	c.plc = plc
	return plc, nil
}

// Close ends the connection (Forward Close, session unregistered).
func (c *Client) Close() {
	if c.plc != nil {
		_ = c.plc.Disconnect()
		c.plc = nil
	}
}

// ConnectionSize is the bytes a message may carry on the connection.
func (c *Client) ConnectionSize() int {
	if c.plc == nil || c.plc.ConnectionSize == 0 {
		return 500
	}
	return int(c.plc.ConnectionSize)
}

// Send sends one request on the connection and returns its reply. A CIP
// error is the reply's status, not an error: only a transport failure is.
func (c *Client) Send(ctx context.Context, q Request) (Reply, error) {
	plc, err := c.conn()
	if err != nil {
		return Reply{}, err
	}
	item, err := plc.GenericCIPMessageWithContext(ctx, gologix.CIPService(q.Service), q.Path, q.Data)
	r := Reply{Service: q.Service}
	var se gologix.CIPStatusError
	switch {
	case err == nil:
	case errors.As(err, &se) && item != nil:
		r.Status = byte(uint16(se.Status) & 0xFF)
		for n := int(uint16(se.Status) >> 8); n > 0; n-- {
			w, werr := item.Uint16()
			if werr != nil {
				break
			}
			r.Ext = append(r.Ext, w)
		}
	default:
		// The connection is in doubt: the next request opens a new one.
		c.Close()
		return r, err
	}
	r.Data = append([]byte(nil), item.Rest()...)
	return r, nil //nolint:nilerr // a CIP status is the reply's (r.Status), not a transport failure
}

// Result is what one read gave.
type Result struct {
	Value interface{}
	Type  Type
	Err   error
}

// Read reads tags: Logix symbols batched into Multiple Service Packets as
// many as the connection carries (requests and their answers), generic
// attributes one Get_Attribute_Single each. A failed packet (a device that
// has no Multiple Service Packet) is asked again one request at a time.
func (c *Client) Read(ctx context.Context, refs []*PointRef, dataTypes []string) ([]Result, error) {
	out := make([]Result, len(refs))
	if _, err := c.conn(); err != nil {
		return out, err
	}
	budget := c.ConnectionSize() - 40
	var batch []int
	reqSize, respSize := 0, 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := c.readBatch(ctx, refs, batch, out)
		batch, reqSize, respSize = batch[:0], 0, 0
		return err
	}
	for i, r := range refs {
		if r.Generic {
			out[i] = c.readAttribute(ctx, r, dataTypes[i])
			if out[i].Err != nil && !isCIP(out[i].Err) {
				return out, out[i].Err
			}
			continue
		}
		q := ReadTagRequest(r.Path())
		qs := len(q.Bytes()) + 2
		rs := 4 + 2 + 4 + 8
		if dataTypes[i] == "STRING" || r.Type.IsString() {
			rs = 4 + 2 + 4 + 88
		}
		if len(batch) > 0 && (reqSize+qs > budget || respSize+rs > budget || len(batch) >= 100) {
			if err := flush(); err != nil {
				return out, err
			}
		}
		batch = append(batch, i)
		reqSize += qs
		respSize += rs
	}
	return out, flush()
}

func isCIP(err error) bool {
	var se *StatusError
	return errors.As(err, &se)
}

func (c *Client) readBatch(ctx context.Context, refs []*PointRef, batch []int, out []Result) error {
	if len(batch) == 1 {
		r, err := c.Send(ctx, ReadTagRequest(refs[batch[0]].Path()))
		if err != nil {
			return err
		}
		out[batch[0]] = c.decodeRead(refs[batch[0]], &r)
		return nil
	}
	reqs := make([]Request, len(batch))
	for j, i := range batch {
		reqs[j] = ReadTagRequest(refs[i].Path())
	}
	r, err := c.Send(ctx, Request{Service: SvcMultipleService, Path: MultipleServicePath, Data: MultipleServiceData(reqs)})
	if err != nil {
		return err
	}
	if r.Status != 0 && r.Status != 0x1E {
		// No Multiple Service Packet here: one at a time.
		for _, i := range batch {
			one, serr := c.Send(ctx, ReadTagRequest(refs[i].Path()))
			if serr != nil {
				return serr
			}
			out[i] = c.decodeRead(refs[i], &one)
		}
		return nil
	}
	replies, err := ParseMultipleService(r.Data, len(batch))
	if err != nil {
		return err
	}
	for j, i := range batch {
		out[i] = c.decodeRead(refs[i], &replies[j])
	}
	return nil
}

func (c *Client) decodeRead(ref *PointRef, r *Reply) Result {
	if err := r.Err(); err != nil {
		return Result{Err: err}
	}
	v, t, err := DecodeReadTag(r.Data)
	if err != nil {
		return Result{Type: t, Err: err}
	}
	c.mu.Lock()
	c.types[ref.Symbol] = t
	c.mu.Unlock()
	if ref.Bit >= 0 {
		if t.Size() == 0 || t == TypeBOOL || t == TypeREAL || t == TypeLREAL {
			return Result{Type: t, Err: fmt.Errorf("%s is a %s: no bits to read", ref.Symbol, t)}
		}
		b, berr := Bit(v, ref.Bit)
		return Result{Value: b, Type: TypeBOOL, Err: berr}
	}
	return Result{Value: v, Type: t}
}

func attributeType(ref *PointRef, dataType string) Type {
	if ref.Type != 0 {
		return ref.Type
	}
	t := TypeForDataType(dataType)
	if t == TypeSTRING {
		return TypeShortString // what identity-like attributes are
	}
	return t
}

func (c *Client) readAttribute(ctx context.Context, ref *PointRef, dataType string) Result {
	r, err := c.Send(ctx, Request{Service: SvcGetAttributeSingle, Path: ref.Path()})
	if err != nil {
		return Result{Err: err}
	}
	if err = r.Err(); err != nil {
		return Result{Err: err}
	}
	t := attributeType(ref, dataType)
	v, err := DecodeValue(t, r.Data)
	return Result{Value: v, Type: t, Err: err}
}

// Write writes a value: Set_Attribute_Single for a generic attribute,
// Read-Modify-Write for a bit, Write Tag with the type the controller
// answered with (read first when not known yet) for the rest.
func (c *Client) Write(ctx context.Context, ref *PointRef, dataType string, v interface{}) error {
	if ref.Generic {
		val, err := EncodeValue(attributeType(ref, dataType), v)
		if err != nil {
			return err
		}
		r, err := c.Send(ctx, Request{Service: SvcSetAttributeSingle, Path: ref.Path(), Data: val})
		if err != nil {
			return err
		}
		return r.Err()
	}
	c.mu.Lock()
	t, known := c.types[ref.Symbol]
	c.mu.Unlock()
	if !known {
		base := *ref
		base.Bit = -1
		res, err := c.Read(ctx, []*PointRef{&base}, []string{dataType})
		if err != nil {
			return err
		}
		if res[0].Err != nil {
			return res[0].Err
		}
		t = res[0].Type
	}
	var q Request
	var err error
	if ref.Bit >= 0 {
		on, ferr := toFloat(v)
		if ferr != nil {
			return ferr
		}
		q, err = BitWriteRequest(ref.Path(), t.Size(), ref.Bit, on != 0)
	} else {
		q, err = WriteTagRequest(ref.Path(), t, v)
	}
	if err != nil {
		return err
	}
	r, err := c.Send(ctx, q)
	if err != nil {
		return err
	}
	return r.Err()
}

// Identity is the device's identity object (class 1, instance 1).
type Identity struct {
	Vendor      uint16 `json:"vendor"`
	VendorName  string `json:"vendor_name"`
	ProductName string `json:"product_name"`
	Revision    string `json:"revision"`
	Serial      string `json:"serial"`
}

// ReadIdentity reads the identity object's vendor, revision, serial number
// and product name.
func (c *Client) ReadIdentity(ctx context.Context) (Identity, error) {
	var id Identity
	get := func(attr uint32) ([]byte, error) {
		r, err := c.Send(ctx, Request{Service: SvcGetAttributeSingle, Path: LogicalPath(1, 1, attr, true)})
		if err != nil {
			return nil, err
		}
		return r.Data, r.Err()
	}
	b, err := get(7)
	if err != nil {
		return id, err
	}
	if v, derr := DecodeValue(TypeShortString, b); derr == nil {
		id.ProductName = strings.TrimSpace(v.(string))
	}
	if b, err = get(1); err == nil && len(b) >= 2 {
		id.Vendor = uint16(b[0]) | uint16(b[1])<<8
		id.VendorName = VendorName(id.Vendor)
	}
	if b, err = get(4); err == nil && len(b) >= 2 {
		id.Revision = fmt.Sprintf("%d.%03d", b[0], b[1])
	}
	if b, err = get(6); err == nil && len(b) >= 4 {
		id.Serial = fmt.Sprintf("%02X%02X%02X%02X", b[3], b[2], b[1], b[0])
	}
	return id, nil
}

// VendorName names the vendors one meets most.
func VendorName(id uint16) string {
	switch id {
	case 1:
		return "Rockwell Automation/Allen-Bradley"
	case 5:
		return "Rockwell Automation/Reliance Electric"
	case 40:
		return "WAGO"
	case 44:
		return "Schneider Electric"
	case 47:
		return "OMRON"
	case 90:
		return "HMS Industrial Networks"
	case 283:
		return "Hilscher"
	case 674:
		return "Phoenix Contact"
	case 808:
		return "Siemens"
	}
	return ""
}

// TagInfo is a tag of the controller's list.
type TagInfo struct {
	Name    string   `json:"name"`    // "Motor_Speed", "Program:Main.Counter"
	Program string   `json:"program"` // "" for controller scope
	Type    string   `json:"type"`    // "DINT", or the structure's name
	Code    uint16   `json:"type_code"`
	Dims    []int    `json:"dims"`
	Members []Member `json:"members,omitempty"`
}

// Member is a structure's member.
type Member struct {
	Name  string   `json:"name"`
	Type  string   `json:"type"`
	Code  uint16   `json:"type_code"`
	Array int      `json:"array,omitempty"`
	Sub   []Member `json:"members,omitempty"`
}

// ListTags uploads the controller's tag list (Symbol object, controller
// and program scope) with the members of its structures.
func (c *Client) ListTags(ctx context.Context) ([]TagInfo, error) {
	plc, err := c.conn()
	if err != nil {
		return nil, err
	}
	plc.KnownTags = map[string]gologix.KnownTag{}
	if err := plc.ListAllTagsWithContext(ctx, 0); err != nil {
		return nil, err
	}
	templates := map[uint16]*gologix.UDTDescriptor{}
	var out []TagInfo
	for _, kt := range plc.KnownTags {
		name := kt.Name
		t := TagInfo{Name: name, Code: uint16(kt.Info.Type) | uint16(kt.Info.TypeInfo)<<8}
		if kt.Parent != nil {
			t.Program = kt.Parent.Name
			if !strings.HasPrefix(strings.ToLower(name), "program:") {
				t.Name = "Program:" + kt.Parent.Name + "." + name
			}
		} else if strings.HasPrefix(name, "Program:") {
			continue // the program itself
		}
		t.Dims = append(t.Dims, kt.Array_Order...)
		if kt.Info.Atomic() {
			t.Type = gologix.CIPType(kt.Info.Type).String()
			if tt, ok := typeNames[Type(kt.Info.Type)]; ok {
				t.Type = tt
			}
		} else {
			id := kt.Info.Template_ID()
			u := kt.UDT
			if u == nil {
				if cached, ok := templates[id]; ok {
					u = cached
				} else if d, lerr := plc.ListMembersWithContext(ctx, uint32(id)); lerr == nil {
					u = &d
				}
			}
			if u != nil {
				templates[id] = u
				t.Type = u.Name
				t.Members = members(u, 0)
			} else {
				t.Type = fmt.Sprintf("struct 0x%03X", id)
			}
			if id == LogixStringHandle&0x0FFF || strings.EqualFold(t.Type, "STRING") {
				t.Type, t.Members = "STRING", nil
			}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func members(u *gologix.UDTDescriptor, depth int) []Member {
	var out []Member
	for _, m := range u.Members {
		if m.Name == "" || strings.HasPrefix(m.Name, "ZZZZZZZZZZ") || strings.HasPrefix(m.Name, "__") {
			continue // hidden: the host of a structure's BOOLs
		}
		mm := Member{Name: m.Name, Code: m.Info.Type}
		ct := Type(m.Info.CIPType())
		if n, ok := typeNames[ct]; ok && m.UDT == nil {
			mm.Type = n
		} else if m.UDT != nil {
			mm.Type = m.UDT.Name
			if strings.EqualFold(m.UDT.Name, "STRING") {
				mm.Type = "STRING"
			} else if depth < 4 {
				mm.Sub = members(m.UDT, depth+1)
			}
		} else {
			mm.Type = gologix.CIPType(m.Info.CIPType()).String()
		}
		if m.Info.Type&0x2000 != 0 { // an array member
			mm.Array = int(m.Info.Info)
		}
		out = append(out, mm)
	}
	return out
}

// Leaves are the importable paths of a tag: itself when atomic or a
// STRING, else each atomic member (recursively; arrays as their first
// element), with the type each reads as.
func (t *TagInfo) Leaves() []Leaf {
	base := t.Name
	if len(t.Dims) > 0 {
		zeros := make([]string, len(t.Dims))
		for i := range zeros {
			zeros[i] = "0"
		}
		base += "[" + strings.Join(zeros, ",") + "]"
	}
	if len(t.Members) == 0 {
		if _, ok := typeByName[t.Type]; !ok {
			return nil
		}
		return []Leaf{{Path: base, Type: t.Type}}
	}
	return leaves(base, t.Members)
}

// Leaf is a path that reads one value.
type Leaf struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

func leaves(prefix string, ms []Member) []Leaf {
	var out []Leaf
	for _, m := range ms {
		p := prefix + "." + m.Name
		if m.Array > 0 {
			p += "[0]"
		}
		if len(m.Sub) > 0 {
			out = append(out, leaves(p, m.Sub)...)
			continue
		}
		if _, ok := typeByName[m.Type]; ok {
			out = append(out, Leaf{Path: p, Type: m.Type})
		}
	}
	return out
}
