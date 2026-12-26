package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// Who tries a script sees what it gives, also what is not a number, and why it
// fails.
func TestADecoderIsTried(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for request, want := range map[string]string{
		`{"payload":"21.5","script":"function decode(m){ return {temp: parseFloat(m.text), hum: parseFloat(m.text.split(';')[1])}; }"}`: `"values":{"hum":"NaN","temp":21.5}`,
		`{"payload":"21.5","script":"function decode(m){ throw new Error('bad frame'); }"}`:                                             `bad frame`,
		`{"payload":"21.5","preset":"nobody"}`: `unknown decoder preset nobody`,
		`{"payload":"21.5"}`:                   `choose a preset or write a script`,
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(request))
		NewDecodersHandler().Test(c)
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", request, w.Code, w.Body)
		}
	}
}

func TestAGatewayIsSavedWithAScriptThatLoads(t *testing.T) {
	for script, want := range map[string]string{
		"function decode(m){ return {}; }": "", "var x = 1;": "must define a function decode", "function decode( {": "does not compile",
	} {
		err := checkConnection(t.Context(), "MQTT", models.ConnectionConfig{"host": "broker", "decoder_script": script})
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", script, err)
		}
	}
}
