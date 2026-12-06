package cmd

import "testing"

func TestUNSTreePath(t *testing.T) {
	cases := map[[2]string]string{
		{"", ""}:                      "/api/uns/tree?path=",
		{"/plant/hall 1/", ""}:        "/api/uns/tree?path=plant%2Fhall+1",
		{"plant", "pressure"}:         "/api/uns/tree?q=pressure",
		{"", "linea-a/pressa-1/temp"}: "/api/uns/tree?q=linea-a%2Fpressa-1%2Ftemp",
	}
	for in, want := range cases {
		if got := unsTreePath(in[0], in[1]); got != want {
			t.Errorf("unsTreePath(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
	found := false
	for _, tool := range unsTools() {
		found = found || tool.Name == "browse_uns"
	}
	if !found {
		t.Fatal("no browse_uns tool")
	}
}
