package enip

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
)

// TagInfo is a tag of the controller's list.
type TagInfo struct {
	Name    string   `json:"name"`    // "Motor_Speed", "Program:Main.Counter"
	Program string   `json:"program"` // "" for the controller's own
	Type    string   `json:"type"`    // "DINT", or the structure's name
	Code    uint16   `json:"type_code"`
	Dims    []int    `json:"dims"`
	Members []Member `json:"members,omitempty"`
}

// Member is a member of a structure.
type Member struct {
	Name  string   `json:"name"`
	Type  string   `json:"type"`
	Code  uint16   `json:"type_code"`
	Array int      `json:"array,omitempty"`
	Sub   []Member `json:"members,omitempty"`
}

const (
	symbolStruct = 0x8000
	symbolSystem = 0x1000
	symbolArray  = 0x6000 // the number of dimensions
	symbolType   = 0x0FFF // a type, or a structure's template

	// maxDepth is how deep structures in structures are followed.
	maxDepth = 5
)

// ListTags reads the controller's list of tags, its own and the programs',
// with the members of the structures.
func (c *Client) ListTags(ctx context.Context) ([]TagInfo, error) {
	u := uploader{c: c, templates: map[uint16]*template{}, definitions: map[uint16]*definition{}}
	tags, programs, err := u.tags(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, p := range programs {
		more, _, err := u.tags(ctx, p)
		if err != nil {
			return nil, err
		}
		tags = append(tags, more...)
	}
	return tags, nil
}

type uploader struct {
	c           *Client
	templates   map[uint16]*template
	definitions map[uint16]*definition
}

type template struct {
	name    string
	members []Member
	cut     bool // read inside so many others that not all of it was taken
}

// definition is a structure as the controller describes it: its members, and
// for each the number of its structure.
type definition struct {
	bytes []byte
	count int
}

// tags lists a scope: the controller ("") or a program ("Program:Main").
func (u *uploader) tags(ctx context.Context, scope string) (tags []TagInfo, programs []string, err error) {
	var prefix []byte
	if scope != "" {
		prefix = symbolPath([]Segment{{Name: scope}})
	}
	le := binary.LittleEndian
	for from := uint32(0); ; {
		// Three attributes of each: the name, the type, the dimensions.
		r, err := u.c.send(ctx, &request{service: svcInstanceAttributes, path: append(bytes.Clone(prefix), instancePath(classSymbol, from)...),
			data: []byte{3, 0, 1, 0, 2, 0, 8, 0}})
		if err == nil {
			err = r.err()
		}
		if err != nil {
			return nil, nil, err
		}
		next := from
		for b := r.data; len(b) > 0; {
			if len(b) < 6 || len(b) < 20+int(le.Uint16(b[4:])) {
				return nil, nil, fmt.Errorf("the controller's list of tags is cut short")
			}
			n := int(le.Uint16(b[4:]))
			name, rest := string(b[6:6+n]), b[6+n:]
			next = le.Uint32(b) + 1
			code := le.Uint16(rest)
			dims := []int{int(le.Uint32(rest[2:])), int(le.Uint32(rest[6:])), int(le.Uint32(rest[10:]))}
			b = rest[14:]
			switch {
			case scope == "" && strings.HasPrefix(name, "Program:"):
				programs = append(programs, name)
				continue
			case code&symbolSystem != 0 || strings.HasPrefix(name, "__") || !firstRE.MatchString(name):
				continue // the controller's own
			}
			t := TagInfo{Name: name, Code: code, Dims: dims[:code&symbolArray>>13]}
			if scope != "" {
				t.Program = strings.TrimPrefix(scope, "Program:")
				t.Name = scope + "." + name
			}
			if t.Type, t.Members, _, err = u.kind(ctx, code, 0); err != nil {
				return nil, nil, err
			}
			if code&^symbolArray == uint16(TypeDWORD) && len(t.Dims) == 1 {
				t.Type, t.Dims = "BOOL", []int{32 * t.Dims[0]}
			}
			tags = append(tags, t)
		}
		if r.status != statusPartial || next == from {
			return tags, programs, nil
		}
		from = next
	}
}

// kind is the name of a type, and its members if it is a structure. cut: some
// are not there, because they are too deep.
func (u *uploader) kind(ctx context.Context, code uint16, depth int) (name string, members []Member, cut bool, err error) {
	if code&symbolStruct == 0 {
		t := Type(code & symbolType)
		if t&0xF8FF == TypeBOOL {
			t = TypeBOOL // with the bit of its byte
		}
		return t.String(), nil, false, nil
	}
	id := code & symbolType
	t := u.templates[id]
	if t == nil && depth < maxDepth {
		if t, err = u.template(ctx, id, depth); err != nil {
			return "", nil, false, err
		}
		if !t.cut { // it is whole wherever it is found
			u.templates[id] = t
		}
	}
	switch {
	case t == nil:
		return "structure", nil, true, nil
	case t.isText():
		return TypeSTRING.String(), nil, false, nil
	}
	return t.name, t.members, t.cut, nil
}

// isText says whether the structure is a string: a length and characters.
func (t *template) isText() bool {
	m := t.members
	return len(m) == 2 && m[0].Name == "LEN" && m[0].Type == "DINT" && m[1].Name == "DATA" && m[1].Type == "SINT" && m[1].Array > 0
}

// template reads the definition of a structure.
func (u *uploader) template(ctx context.Context, id uint16, depth int) (*template, error) {
	if d := u.definitions[id]; d != nil {
		return u.members(ctx, d.bytes, d.count, depth)
	}
	le := binary.LittleEndian
	path := instancePath(classTemplate, uint32(id))
	// The size of the definition, in words, and the number of members.
	r, err := u.c.send(ctx, &request{service: svcGetAttributeList, path: path, data: []byte{2, 0, 4, 0, 2, 0}})
	if err == nil {
		err = r.err()
	}
	if err == nil && len(r.data) < 16 {
		err = fmt.Errorf("the controller does not say how long the definition is")
	}
	var b []byte
	if err == nil {
		count := int(le.Uint16(r.data[14:]))
		if b, err = u.definition(ctx, path, int(le.Uint32(r.data[6:]))*4-23); err == nil {
			u.definitions[id] = &definition{b, count}
			return u.members(ctx, b, count, depth)
		}
	}
	if Lost(err) {
		return nil, err
	}
	// A structure whose definition the controller does not give, as those of
	// some modules: its tags cannot be offered, the others can.
	return &template{name: fmt.Sprintf("structure 0x%03X", id)}, nil
}

func (u *uploader) definition(ctx context.Context, path []byte, size int) ([]byte, error) {
	le := binary.LittleEndian
	var b []byte
	for len(b) < size {
		r, err := u.c.send(ctx, &request{service: svcReadTemplate, path: path,
			data: le.AppendUint16(le.AppendUint32(nil, uint32(len(b))), uint16(min(size-len(b), 0xFFFF)))})
		if err == nil {
			err = r.err()
		}
		if err != nil {
			return nil, err
		}
		if b = append(b, r.data...); r.status != statusPartial || len(r.data) == 0 {
			break
		}
	}
	return b, nil
}

// members reads a definition: eight bytes for each member, then the names, of
// the structure and of each member.
func (u *uploader) members(ctx context.Context, b []byte, count, depth int) (*template, error) {
	if len(b) < 8*count {
		return nil, fmt.Errorf("the definition of the structure is cut short")
	}
	le := binary.LittleEndian
	names := strings.Split(string(b[8*count:]), "\x00")
	t := &template{}
	t.name, _, _ = strings.Cut(names[0], ";")
	for i := range count {
		if i+1 >= len(names) || names[i+1] == "" || strings.HasPrefix(names[i+1], "ZZZZZZZZZZ") || strings.HasPrefix(names[i+1], "__") {
			continue // the words that hold the BOOLs, and others not for people
		}
		code := le.Uint16(b[8*i+2:])
		m := Member{Name: names[i+1], Code: code}
		if code&symbolArray != 0 {
			m.Array = int(le.Uint16(b[8*i:]))
		}
		var cut bool
		var err error
		if m.Type, m.Sub, cut, err = u.kind(ctx, code, depth+1); err != nil {
			return nil, err
		}
		t.cut = t.cut || cut
		if code&^symbolArray == uint16(TypeDWORD) && m.Array > 0 {
			m.Type, m.Array = "BOOL", 32*m.Array
		}
		t.members = append(t.members, m)
	}
	return t, nil
}

// Leaf is a path that reads one value.
type Leaf struct {
	Path string
	Type Type
}

// Leaves are the values of a tag: itself, or the members of a structure, the
// first element of an array.
func (t *TagInfo) Leaves() []Leaf {
	path := t.Name
	if len(t.Dims) > 0 {
		path += "[" + strings.TrimSuffix(strings.Repeat("0,", len(t.Dims)), ",") + "]"
	}
	return leaves(path, t.Type, t.Members)
}

func leaves(path, kind string, members []Member) []Leaf {
	if len(members) == 0 {
		if t, ok := TypeByName(kind); ok {
			return []Leaf{{Path: path, Type: t}}
		}
		return nil
	}
	var out []Leaf
	for _, m := range members {
		p := path + "." + m.Name
		if m.Array > 0 {
			p += "[0]"
		}
		out = append(out, leaves(p, m.Type, m.Sub)...)
	}
	return out
}
