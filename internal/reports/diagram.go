package reports

import (
	"math"

	"github.com/signintech/gopdf"
)

// Diagram is boxes and the lines between them — the zones and conduits of
// an OT network (docs/modules/OT_ASSETS.md) — drawn by a registered section. The
// positions are in any unit: the drawing is scaled to the page's width.
// The Excel file has no drawing: the section's tables carry the same facts.
type Diagram struct {
	Boxes []DiagramBox
	Links []DiagramLink
}

// DiagramBox is a box: a title, a subtitle and a few lines.
type DiagramBox struct {
	ID       string
	X, Y     float64
	W, H     float64
	Title    string
	Subtitle string
	Items    []string
	Alert    bool
	// Fill colors the box (a heat map's cell); nil: the usual pale grey.
	Fill *[3]uint8
}

// DiagramLink is a line between two boxes.
type DiagramLink struct {
	From, To string
	Label    string
	Alert    bool
	Dashed   bool
}

func (p *pdfWriter) diagram(d *Diagram) {
	if d == nil || len(d.Boxes) == 0 {
		return
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, b := range d.Boxes {
		minX, minY = math.Min(minX, b.X), math.Min(minY, b.Y)
		maxX, maxY = math.Max(maxX, b.X+b.W), math.Max(maxY, b.Y+b.H)
	}
	cw := p.contentWidth()
	maxH := p.h - 2*pdfMargin - pdfFooter - 40
	scale := cw / math.Max(maxX-minX, 1)
	if (maxY-minY)*scale > maxH {
		scale = maxH / math.Max(maxY-minY, 1)
	}
	if scale > 1.2 {
		scale = 1.2
	}
	height := (maxY-minY)*scale + 10
	p.ensure(height)
	top := p.y
	pos := map[string]DiagramBox{}
	for _, b := range d.Boxes {
		b.X = pdfMargin + (b.X-minX)*scale
		b.Y = top + (b.Y-minY)*scale
		b.W *= scale
		b.H *= scale
		pos[b.ID] = b
	}
	red := [3]uint8{220, 38, 38}
	for _, id := range orderBoxes(d.Boxes) {
		b := pos[id]
		p.pdf.SetLineWidth(1)
		if b.Alert {
			p.pdf.SetStrokeColor(red[0], red[1], red[2])
		} else {
			p.pdf.SetStrokeColor(rule[0], rule[1], rule[2])
		}
		if b.Fill != nil {
			p.pdf.SetFillColor(b.Fill[0], b.Fill[1], b.Fill[2])
		} else {
			p.pdf.SetFillColor(250, 250, 250)
		}
		p.pdf.RectFromUpperLeftWithStyle(b.X, b.Y, b.W, b.H, "FD")
		p.font(true, 9)
		p.color(ink)
		p.text(b.X+4, b.Y+4, b.W-8, b.Title, gopdf.Left)
		y := b.Y + 16
		if b.Subtitle != "" {
			p.font(false, 7)
			p.color(muted)
			p.text(b.X+4, y, b.W-8, b.Subtitle, gopdf.Left)
			y += 11
		}
		p.font(false, 7)
		p.color(ink)
		for i, it := range b.Items {
			if y+9 > b.Y+b.H-2 {
				if i < len(b.Items) {
					p.color(muted)
					p.text(b.X+4, y-1, b.W-8, "…", gopdf.Left)
				}
				break
			}
			p.text(b.X+4, y, b.W-8, it, gopdf.Left)
			y += 9
		}
	}
	for _, l := range d.Links {
		a, ok1 := pos[l.From]
		b, ok2 := pos[l.To]
		if !ok1 || !ok2 {
			continue
		}
		// From border to border: the boxes are drawn first, the lines over them.
		x1, y1 := edge(&a, b.X+b.W/2, b.Y+b.H/2)
		x2, y2 := edge(&b, a.X+a.W/2, a.Y+a.H/2)
		col := [3]uint8{82, 82, 91}
		if l.Alert {
			col = red
		}
		p.pdf.SetStrokeColor(col[0], col[1], col[2])
		p.pdf.SetLineWidth(1.4)
		if l.Dashed {
			p.pdf.SetLineType("dashed")
		}
		p.pdf.Line(x1, y1, x2, y2)
		p.pdf.SetLineType("")
		if l.Label != "" {
			p.font(false, 7)
			p.color(col)
			p.text((x1+x2)/2-60, (y1+y2)/2-9, 120, l.Label, gopdf.Center)
		}
	}
	p.y = top + height + 6
}

func orderBoxes(bs []DiagramBox) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.ID
	}
	return out
}

// edge is where the line from a box's center towards (tx, ty) leaves the box.
func edge(b *DiagramBox, tx, ty float64) (float64, float64) {
	cx, cy := b.X+b.W/2, b.Y+b.H/2
	dx, dy := tx-cx, ty-cy
	if dx == 0 && dy == 0 {
		return cx, cy
	}
	t := math.Inf(1)
	if dx != 0 {
		t = math.Min(t, (b.W/2)/math.Abs(dx))
	}
	if dy != 0 {
		t = math.Min(t, (b.H/2)/math.Abs(dy))
	}
	if t > 1 {
		t = 1
	}
	return cx + dx*t, cy + dy*t
}
