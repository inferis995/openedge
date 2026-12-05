package commands

import (
	"fmt"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ReadBackResult is what a driver reports after a write it read back from the
// device: success when the device holds the value written, a failure naming
// what it holds otherwise. A write the device accepted but that could not be
// read back is still a success, said so in the message: the write itself was
// acknowledged.
//
// A result used to mean only that the request was sent: the drivers reported
// the value they had commanded as the read-back, so a PLC that clamped,
// ignored or overwrote a setpoint was reported as holding it.
func ReadBackResult(written, read interface{}, readErr error, dataType string) (success bool, message string, readBack interface{}) {
	if readErr != nil {
		return true, fmt.Sprintf("written; could not read it back: %v", readErr), nil
	}
	if models.SameValue(written, read, dataType) {
		return true, "written and read back", read
	}
	return false, fmt.Sprintf("written, but the device now holds %v", read), read
}
