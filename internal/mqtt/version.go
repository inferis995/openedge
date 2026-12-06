package mqtt

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/version"
)

// Every service binary (core-api, driver-manager, the historian and each
// driver) talks MQTT, so this package is the one place that links
// internal/version into all of them: the release build's
// -X .../internal/version.Version is then set in every binary, and each logs
// it once at start-up. Kept in a file of its own so the MQTT code is not
// touched by version plumbing.
func init() {
	if testing.Testing() {
		return
	}
	version.LogStartup()
}
