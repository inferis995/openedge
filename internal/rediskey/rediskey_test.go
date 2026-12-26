package rediskey

import "testing"

func TestParse(t *testing.T) {
	for text, want := range map[string]Address{
		"plant:oven1:temp": {Key: "plant:oven1:temp"},
		"plant:oven1#temp": {Key: "plant:oven1", Field: "temp"},
		`line\#1:temp`:     {Key: "line#1:temp"},
		`line\#1#t\#2`:     {Key: "line#1", Field: "t#2"},
		`a\b`:              {Key: `a\b`},
		`a\\#b`:            {Key: `a\`, Field: "b"},
		"with space":       {Key: "with space"},
	} {
		if got, err := Parse(text); err != nil || got != want {
			t.Errorf("%s: %+v, %v", text, got, err)
		}
	}
	for _, text := range []string{"", "#", "a#", "#b", "a#b#c"} {
		if got, err := Parse(text); err == nil {
			t.Errorf("%q was accepted as %+v", text, got)
		}
	}
}
