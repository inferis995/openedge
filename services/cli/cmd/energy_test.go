package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// A total known for part of its period says so beside the figure.
func TestEnergyBalanceSaysWhatIsKnown(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"period":{"from":"2026-06-01","to":"2026-07-01"},"bands":["F1"],"roots":[
			{"meter":{"name":"General"},"amount":{"quantity":1000,"coverage":0.99},
			 "children":[{"meter":{"name":"Line 1"},"amount":{"quantity":300,"coverage":0.6}}],
			 "unmetered":{"quantity":700,"coverage":0.795},"unmetered_pct":70}]}`))
	}))
	defer core.Close()
	t.Setenv("OPENEDGE_URL", core.URL)
	t.Setenv("OPENEDGE_TOKEN", "token")

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	energyBalanceCmd.Run(energyBalanceCmd, nil)
	os.Stdout = stdout
	_ = w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{"General": "", "Line 1": "data for 60.0 % of the period", "non misurato": "data for 79.5 % of the period"}
	for _, line := range strings.Split(string(out), "\n") {
		for name, note := range want {
			if !strings.Contains(line, name) {
				continue
			}
			if (note == "" && strings.Contains(line, "data for")) || !strings.Contains(line, note) {
				t.Errorf("%s: %q, want the note %q", name, line, note)
			}
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Errorf("not printed: %v in\n%s", want, out)
	}
}
