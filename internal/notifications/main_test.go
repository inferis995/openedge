package notifications

import (
	"os"
	"testing"
)

// TestMain lets the Slack and Teams channels reach the tests' local servers:
// their client dials under the outbound policy (internal/netguard), which
// refuses loopback unless the operator allows it.
func TestMain(m *testing.M) {
	_ = os.Setenv("OPENEDGE_OUTBOUND_ALLOW", "127.0.0.1")
	os.Exit(m.Run())
}
