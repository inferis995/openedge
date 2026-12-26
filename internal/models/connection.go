package models

import "maps"

// DeviceConnection is how a gateway reaches its device: its connection_config
// without "backup", or with what "backup" changes of it, for the second of a
// pair of redundant devices
// ({"host": "10.0.0.1", "backup": {"host": "10.0.0.2"}}).
func DeviceConnection(c map[string]interface{}, backup bool) map[string]interface{} {
	out := make(map[string]interface{}, len(c))
	maps.Copy(out, c)
	delete(out, "backup")
	if second, ok := c["backup"].(map[string]interface{}); ok && backup {
		maps.Copy(out, second)
	}
	return out
}
