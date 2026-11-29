package handlers

import "testing"

// Local and cloud MQTT writes are enabled separately: an organization that
// takes commands from the cloud does not thereby take them from any login on
// the local broker.
func TestMQTTWriteSettingIsItsOwn(t *testing.T) {
	if MQTTWriteOrgsSetting == CloudWriteOrgsSetting || MQTTWriteOrgsSetting == "" {
		t.Errorf("setting %q", MQTTWriteOrgsSetting)
	}
}
