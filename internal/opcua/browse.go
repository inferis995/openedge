package opcua

import (
	"context"
	"fmt"
	"strings"

	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/ua"
)

// NodeInfo is a node of the server's address space, as the web interface shows
// it.
type NodeInfo struct {
	NodeID      string `json:"node_id"`
	BrowseName  string `json:"name"`
	DisplayName string `json:"display_name"`
	NodeClass   string `json:"node_class"` // Object, Variable, Method
	// DataType is the built-in type of a variable (Int32, Float…), with [n]
	// after it for an array of n elements.
	DataType string `json:"data_type"`
	// ChildrenCount stops at maxChildren.
	ChildrenCount int `json:"children_count"`
}

const maxChildren = 100

// Browse lists what is directly under a node, all of it: a server gives a large
// folder in pieces. It goes one level down and no further, so that references
// that turn in a circle do no harm.
func (c *Client) Browse(ctx context.Context, parent string) ([]NodeInfo, error) {
	a, err := ParseAddress(parent)
	if err != nil {
		return nil, err
	}
	points, err := c.Resolve(ctx, []Address{a})
	if err != nil {
		return nil, err
	}
	if points[0].wrong != nil {
		return nil, points[0].wrong
	}
	refs, err := c.references(ctx, points[0].node)
	if err != nil {
		return nil, err
	}
	nodes, ids := []NodeInfo{}, []*ua.NodeID{}
	seen := map[string]bool{points[0].node.String(): true}
	for _, r := range refs {
		n := c.local(r.NodeID)
		if n == nil || seen[n.String()] {
			continue
		}
		seen[n.String()] = true
		nodes = append(nodes, NodeInfo{NodeID: n.String(), BrowseName: r.BrowseName.Name, DisplayName: r.DisplayName.Text,
			NodeClass: strings.TrimPrefix(r.NodeClass.String(), "NodeClass")})
		ids = append(ids, n)
	}
	if err := c.countChildren(ctx, nodes, ids); err != nil {
		return nil, err
	}
	return nodes, c.readTypes(ctx, nodes, ids)
}

// local is a node of this server, nil if it is on another one.
func (c *Client) local(n *ua.ExpandedNodeID) *ua.NodeID {
	if n == nil || n.NodeID == nil || n.HasServerIndex() && n.ServerIndex != 0 {
		return nil
	}
	out := ua.NewNodeIDFromExpandedNodeID(n)
	if n.HasNamespaceURI() {
		for i, uri := range c.ua.Namespaces() {
			if uri == n.NamespaceURI && out.SetNamespace(uint16(i)) == nil { //nolint:gosec // a server has at most 65535 namespaces
				return out
			}
		}
		return nil
	}
	return out
}

func children(n *ua.NodeID, mask ua.BrowseResultMask) *ua.BrowseDescription {
	return &ua.BrowseDescription{NodeID: n, BrowseDirection: ua.BrowseDirectionForward, IncludeSubtypes: true,
		ReferenceTypeID: ua.NewNumericNodeID(0, id.HierarchicalReferences),
		NodeClassMask:   uint32(ua.NodeClassObject | ua.NodeClassVariable | ua.NodeClassMethod), ResultMask: uint32(mask)}
}

// view is the address space, whole.
func view() *ua.ViewDescription { return &ua.ViewDescription{ViewID: ua.NewTwoByteNodeID(0)} }

func (c *Client) references(ctx context.Context, n *ua.NodeID) ([]*ua.ReferenceDescription, error) {
	resp, err := call[*ua.BrowseResponse](ctx, c, &ua.BrowseRequest{View: view(), RequestedMaxReferencesPerNode: atOnce,
		NodesToBrowse: []*ua.BrowseDescription{children(n, ua.BrowseResultMaskAll)}})
	if err != nil {
		return nil, err
	}
	results := resp.Results
	var refs []*ua.ReferenceDescription
	for {
		if len(results) != 1 {
			return nil, fmt.Errorf("the server answered with %d results to a request to browse one node", len(results))
		}
		if isBad(results[0].StatusCode) {
			return nil, statusError(codeOf(results[0].StatusCode))
		}
		refs = append(refs, results[0].References...)
		if len(results[0].ContinuationPoint) == 0 {
			return refs, nil
		}
		next, err := call[*ua.BrowseNextResponse](ctx, c, &ua.BrowseNextRequest{ContinuationPoints: [][]byte{results[0].ContinuationPoint}})
		if err != nil {
			return nil, err
		}
		results = next.Results
	}
}

func (c *Client) countChildren(ctx context.Context, nodes []NodeInfo, ids []*ua.NodeID) error {
	return batches(len(nodes), &c.maxBrowse, func(from, to int) error {
		req := &ua.BrowseRequest{View: view(), RequestedMaxReferencesPerNode: maxChildren}
		for _, n := range ids[from:to] {
			req.NodesToBrowse = append(req.NodesToBrowse, children(n, ua.BrowseResultMaskNone))
		}
		resp, err := call[*ua.BrowseResponse](ctx, c, req)
		if err != nil {
			return err
		}
		var rest [][]byte
		for i, r := range resp.Results {
			if from+i < to {
				nodes[from+i].ChildrenCount = len(r.References)
			}
			if len(r.ContinuationPoint) > 0 {
				rest = append(rest, r.ContinuationPoint)
			}
		}
		if len(rest) > 0 {
			// The server keeps where it stopped until it is told to forget it.
			_, err = call[*ua.BrowseNextResponse](ctx, c, &ua.BrowseNextRequest{ReleaseContinuationPoints: true, ContinuationPoints: rest})
		}
		return err
	})
}

// readTypes finds the built-in type of the variables. The declared one can be
// an enumeration or a type of the vendor: the value they have now tells what it
// is made of.
func (c *Client) readTypes(ctx context.Context, nodes []NodeInfo, ids []*ua.NodeID) error {
	var variables []int
	var ask []*ua.ReadValueID
	for i := range nodes {
		if nodes[i].NodeClass == "Variable" {
			variables = append(variables, i)
			ask = append(ask, &ua.ReadValueID{NodeID: ids[i], AttributeID: ua.AttributeIDDataType},
				&ua.ReadValueID{NodeID: ids[i], AttributeID: ua.AttributeIDValue})
		}
	}
	answers, err := c.read(ctx, ask, 0)
	if err != nil {
		return err
	}
	for k, i := range variables {
		declared, value := nodeIn(answers[2*k].Value), answers[2*k+1].Value
		switch {
		case value != nil && value.Type() != ua.TypeIDNull:
			nodes[i].DataType = typeName(value.Type())
			if value.Has(ua.VariantArrayValues) {
				nodes[i].DataType += fmt.Sprintf("[%d]", value.ArrayLength())
			}
		case declared != nil && declared.Namespace() == 0 && builtIn[declared.IntID()] != nil:
			nodes[i].DataType = typeName(ua.TypeID(declared.IntID())) //nolint:gosec // one of the few in builtIn
		}
	}
	return nil
}

// nodeIn is the node id that a value is, nil if it is something else.
func nodeIn(v *ua.Variant) *ua.NodeID {
	if v == nil {
		return nil
	}
	return v.NodeID()
}

// typeName is a type as the specification writes it.
func typeName(t ua.TypeID) string {
	name := strings.TrimPrefix(t.String(), "TypeID")
	switch t {
	case ua.TypeIDUint16, ua.TypeIDUint32, ua.TypeIDUint64:
		name = "UI" + strings.TrimPrefix(name, "Ui")
	case ua.TypeIDGUID:
		name = "Guid"
	case ua.TypeIDExtensionObject:
		name = "Structure"
	}
	return name
}
