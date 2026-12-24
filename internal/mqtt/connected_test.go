package mqtt

import (
	"testing"

	paho "github.com/eclipse/paho.mqtt.golang"
)

// reconnecting is paho's client while the broker is away: it says it is
// connected, because it will be.
type reconnecting struct{ paho.Client }

func (reconnecting) IsConnected() bool      { return true }
func (reconnecting) IsConnectionOpen() bool { return false }

// core-api asks this to tell the operators that the broker is down.
func TestAClientThatIsReconnectingIsNotConnected(t *testing.T) {
	if (&Client{client: reconnecting{}}).IsConnected() {
		t.Fatal("the broker is down and the client says it is connected")
	}
}
