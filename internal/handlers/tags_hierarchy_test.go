package handlers

import (
	"reflect"
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// The tree has the order of the rows, also when two entries share a name and
// their rows come mixed.
func TestTagHierarchyKeepsTheOrderOfTheRows(t *testing.T) {
	row := func(id, site, area, gateway int) TagWithHierarchy {
		return TagWithHierarchy{Tag: models.Tag{ID: id, GatewayID: gateway}, OrgID: 1, SiteID: site, AreaID: area}
	}
	rows := []TagWithHierarchy{row(1, 9, 90, 900), row(2, 9, 90, 901), row(3, 9, 90, 900), row(4, 9, 80, 800), row(5, 3, 30, 300)}
	var got []int
	for _, o := range buildTagHierarchy(rows) {
		for _, s := range o.Sites {
			got = append(got, s.ID)
			for _, a := range s.Areas {
				got = append(got, a.ID)
				for _, g := range a.Gateways {
					got = append(got, g.ID)
					for _, tag := range g.Tags {
						got = append(got, tag.ID)
					}
				}
			}
		}
	}
	want := []int{9, 90, 900, 1, 3, 901, 2, 80, 800, 4, 3, 30, 300, 5}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tree %v, want %v", got, want)
	}
	if tree := buildTagHierarchy(nil); tree == nil || len(tree) != 0 {
		t.Fatalf("no tags must give an empty list, got %v", tree)
	}
}
