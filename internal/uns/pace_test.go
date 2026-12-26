package uns

import "testing"

func TestPace(t *testing.T) {
	const day = 86_400_000
	type reading struct{ after, gone int64 } // ms, after the one before
	for _, c := range []struct {
		what      string
		likely    bool
		readings  []reading
		log, sure bool
	}{
		{"the first one", true, nil, true, false},
		{"the first one of a tag without any", false, nil, false, false},
		{"too soon to tell", true, []reading{{4000, 4000}, {4000, 4000}}, true, false},
		{"as fast as time", true, []reading{{10_000, 10_000}}, false, true},
		{"slow by seconds a day", true, []reading{{day, day - 3000}, {day, day - 3000}}, false, true},
		{"a minute in a second", false, []reading{{1000, 60_000}}, true, true},
		{"a log that is over", true, []reading{{1000, day}, {1000, day}, {30_000, 30_000}}, false, true},
		{"another date again", false, []reading{{1000, day}, {1000, -30 * day}}, false, false},
	} {
		var p Pace
		arrived, taken := int64(2_000_000_000_000), int64(1_700_000_000_000)
		log, sure := p.Next(arrived, taken, c.likely)
		for _, r := range c.readings {
			arrived, taken = arrived+r.after, taken+r.gone
			log, sure = p.Next(arrived, taken, c.likely)
		}
		if log != c.log || sure != c.sure {
			t.Errorf("%s: log %v, sure %v", c.what, log, sure)
		}
	}
}
