package shifts

import "testing"

func factory() []Shift {
	wd := []int{1, 2, 3, 4, 5}
	return []Shift{
		{Name: "Mattina", StartMin: 360, EndMin: 840, Weekdays: wd, Platform: true},
		{Name: "Pomeriggio", StartMin: 840, EndMin: 1320, Weekdays: wd, Platform: true},
		{Name: "Notte", StartMin: 1320, EndMin: 360, Weekdays: wd, Platform: true, Wraps: true},
	}
}

// The seeded shifts nobody changed are recognized; any change makes them a
// plant's own.
func TestFactoryDefault(t *testing.T) {
	if !FactoryDefault(factory()) {
		t.Fatal("the seeded shifts were not recognized")
	}
	weekend := factory()
	weekend[0].Weekdays = []int{1, 2, 3, 4, 5, 6}
	ownOrg := factory()
	ownOrg[1].Platform = false
	moved := factory()
	moved[2].StartMin = 1380
	for name, list := range map[string][]Shift{
		"a shift on Saturday": weekend, "an organization's own": ownOrg, "a time changed": moved,
		"two shifts": factory()[:2], "none": nil,
	} {
		if FactoryDefault(list) {
			t.Errorf("%s: taken for the factory default", name)
		}
	}
}
