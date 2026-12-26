package opcua

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gopcua/opcua/ua"
)

// Read reads points, in as few requests as the server allows. A value can be
// as old as maxAge: a server that keeps the values of its devices need not ask
// them again. An error is of the session, what is wrong with a point is in its
// Value.
func (c *Client) Read(ctx context.Context, points []Point, maxAge time.Duration) ([]Value, error) {
	nodes := make([]*ua.ReadValueID, len(points))
	for i, p := range points {
		nodes[i] = p.read()
	}
	answers, err := c.read(ctx, nodes, maxAge)
	if err != nil {
		return nil, err
	}
	values := make([]Value, len(points))
	for i, p := range points {
		values[i] = p.value(answers[i])
	}
	return values, nil
}

func (p Point) read() *ua.ReadValueID {
	return &ua.ReadValueID{NodeID: p.node, AttributeID: ua.AttributeIDValue, IndexRange: p.indexRange(), DataEncoding: &ua.QualifiedName{}}
}

func (c *Client) read(ctx context.Context, nodes []*ua.ReadValueID, maxAge time.Duration) ([]*ua.DataValue, error) {
	out := make([]*ua.DataValue, 0, len(nodes))
	for _, n := range nodes {
		n.DataEncoding = &ua.QualifiedName{}
	}
	err := batches(len(nodes), &c.maxRead, func(from, to int) error {
		values, err := c.readSome(ctx, nodes[from:to], maxAge)
		out = append(out, values...)
		return err
	})
	return out, err
}

// readSome is one request, or more when the answer is too much: an array of a
// million elements among a thousand numbers must not cost them all.
func (c *Client) readSome(ctx context.Context, nodes []*ua.ReadValueID, maxAge time.Duration) ([]*ua.DataValue, error) {
	resp, err := call[*ua.ReadResponse](ctx, c, &ua.ReadRequest{MaxAge: float64(maxAge / time.Millisecond),
		TimestampsToReturn: ua.TimestampsToReturnSource, NodesToRead: nodes})
	switch {
	case err == nil && len(resp.Results) != len(nodes):
		return nil, fmt.Errorf("the server answered with %d values to a request for %d", len(resp.Results), len(nodes))
	case err == nil:
		return resp.Results, nil
	case !tooMuch(err):
		return nil, err
	case len(nodes) == 1:
		return []*ua.DataValue{{Status: ua.StatusBadResponseTooLarge}}, nil
	}
	half := len(nodes) / 2
	first, err := c.readSome(ctx, nodes[:half], maxAge)
	if err != nil {
		return nil, err
	}
	second, err := c.readSome(ctx, nodes[half:], maxAge)
	return append(first, second...), err
}

func tooMuch(err error) bool {
	if _, ok := err.(unreadable); ok {
		return true
	}
	for _, code := range []ua.StatusCode{ua.StatusBadResponseTooLarge, ua.StatusBadRequestTooLarge, ua.StatusBadTCPMessageTooLarge,
		ua.StatusBadEncodingLimitsExceeded, ua.StatusBadEncodingError, ua.StatusBadDecodingError} {
		if errors.Is(err, code) {
			return true
		}
	}
	return false
}

// BuildInfo is what the server says it is, by the names of the specification
// (ProductName, SoftwareVersion…).
func (c *Client) BuildInfo(ctx context.Context) (map[string]string, error) {
	names := []string{"ProductName", "ProductUri", "ManufacturerName", "SoftwareVersion", "BuildNumber", "BuildDate"}
	points := make([]Point, len(names))
	for i := range names {
		points[i] = Point{node: ua.NewNumericNodeID(0, 2261+uint32(i))} //nolint:gosec // six of them
	}
	values, err := c.Read(ctx, points, 0)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i, v := range values {
		if v.Err == nil && v.Value != nil {
			out[names[i]] = fmt.Sprint(v.Value)
		}
	}
	return out, nil
}
