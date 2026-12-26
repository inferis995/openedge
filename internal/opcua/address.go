package opcua

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gopcua/opcua/ua"
)

// Address is a point as a tag names it: a node, in the notation of OPC UA
// (ns=2;s=Line1.Speed), and [n] after it for one element of an array.
type Address struct {
	uri string // the namespace, when the address has its name and not its number
	ns  uint16
	id  string // s=Line1.Speeds[3]
	// array is id without [3], "" when there is none, and index the 3.
	array string
	index int
}

var (
	addressForm = regexp.MustCompile(`^(?:(?:ns=(\d+)|nsu=([^;]+));)?([isgb])=(.+)$`)
	elementForm = regexp.MustCompile(`^(.+)\[(\d{1,9})\]$`)
	guidForm    = regexp.MustCompile(`^[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$`)
)

// ParseAddress reads the address of a tag.
func ParseAddress(text string) (Address, error) {
	text = strings.TrimSpace(text)
	m := addressForm.FindStringSubmatch(text)
	if m == nil {
		return Address{}, fmt.Errorf("%q is not an OPC UA node: write it as ns=2;s=Line1.Speed, ns=2;i=1042 or nsu=http://vendor.com/plc;s=Line1.Speed, "+
			"with [3] after it for one element of an array", text)
	}
	a := Address{uri: m[2], id: m[3] + "=" + m[4]}
	if m[1] != "" {
		ns, err := strconv.ParseUint(m[1], 10, 16)
		if err != nil {
			return Address{}, fmt.Errorf("%q: the namespace must be a number from 0 to 65535", text)
		}
		a.ns = uint16(ns)
	}
	kind, id := m[3], m[4]
	if e := elementForm.FindStringSubmatch(id); e != nil {
		a.array, a.index = kind+"="+e[1], atoi(e[2])
		id = e[1]
	}
	switch kind {
	case "i":
		if _, err := strconv.ParseUint(id, 10, 32); err != nil {
			return Address{}, fmt.Errorf("%q: after i= goes a number from 0 to 4294967295", text)
		}
	case "g":
		if !guidForm.MatchString(id) {
			return Address{}, fmt.Errorf("%q: after g= goes a GUID, as 09087e75-8e5e-499b-954f-f2a9603db28a", text)
		}
	case "b":
		if _, err := base64.StdEncoding.DecodeString(id); err != nil {
			return Address{}, fmt.Errorf("%q: after b= goes an identifier in base64", text)
		}
	case "s":
		if len(id) > 4096 {
			return Address{}, fmt.Errorf("the node's name is %d characters long, the most is 4096", len(id))
		}
	}
	return a, nil
}

func atoi(digits string) int {
	n, _ := strconv.Atoi(digits)
	return n
}

// CheckAddress says what is wrong with a tag's address. Its data type cannot
// be told from it: the server knows it, and the first reading says if the
// tag's does not match.
func CheckAddress(text string) error {
	_, err := ParseAddress(text)
	return err
}

// Point is an address in the terms of one server, as long as its session
// lasts: the numbers of the namespaces can change when it restarts.
type Point struct {
	node    *ua.NodeID
	element bool // only the element index of the node's array
	index   int
	wrong   error // the server cannot have it
}

func (p Point) String() string {
	if p.element {
		return fmt.Sprintf("%s[%d]", p.node, p.index)
	}
	return p.node.String()
}

// indexRange is the element, as a request asks for it.
func (p Point) indexRange() string {
	if p.element {
		return strconv.Itoa(p.index)
	}
	return ""
}

// Resolve finds the points of the addresses. An address that this server cannot
// have is a point too, and reading it says why.
//
// ns=3;s="DB1"."Levels"[2] can be a node of its own, as in the S7-1500, or an
// element of the array ns=3;s="DB1"."Levels": the server is asked.
func (c *Client) Resolve(ctx context.Context, addresses []Address) ([]Point, error) {
	points := make([]Point, len(addresses))
	namespaces := c.ua.Namespaces()
	var ask []*ua.ReadValueID
	var asked []int
	for i, a := range addresses {
		ns := a.ns
		if a.uri != "" {
			n := slices.Index(namespaces, a.uri)
			if n < 0 {
				points[i] = Point{node: ua.NewTwoByteNodeID(0),
					wrong: fmt.Errorf("the server has no namespace %s; it has %s", a.uri, strings.Join(namespaces, ", "))}
				continue
			}
			ns = uint16(n) //nolint:gosec // a server has at most 65535 namespaces
		}
		node := func(id string) *ua.NodeID { return ua.MustParseNodeID(fmt.Sprintf("ns=%d;%s", ns, id)) }
		if a.array == "" {
			points[i] = Point{node: node(a.id)}
			continue
		}
		points[i] = Point{node: node(a.array), element: true, index: a.index}
		if strings.HasPrefix(a.id, "s=") {
			ask = append(ask, &ua.ReadValueID{NodeID: node(a.id), AttributeID: ua.AttributeIDNodeClass})
			asked = append(asked, i)
		}
	}
	found, err := c.read(ctx, ask, 0)
	if err != nil {
		return nil, err
	}
	for k, i := range asked {
		if found[k].Status == ua.StatusOK && found[k].Value != nil {
			points[i] = Point{node: ask[k].NodeID}
		}
	}
	return points, nil
}
