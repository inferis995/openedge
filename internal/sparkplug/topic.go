package sparkplug

import (
	"fmt"
	"strings"
)

// Topics are built by Topic (identity.go) from levels that are valid as
// they are: GroupID, EdgeNodeID and the device ids of Devices.

// ParseTopic parses a Sparkplug B topic and returns its components.
// Supports both node-level (4 parts: NBIRTH, NDEATH, NDATA, NCMD)
// and device-level (5+ parts: DBIRTH, DDEATH, DDATA, DCMD) messages.
func ParseTopic(topic string) (*TopicInfo, error) {
	parts := strings.Split(topic, "/")
	if len(parts) < 4 {
		return nil, fmt.Errorf("invalid Sparkplug B topic format: %s", topic)
	}

	if parts[0] != Namespace {
		return nil, fmt.Errorf("not a Sparkplug B topic (expected namespace %s): %s", Namespace, topic)
	}

	info := &TopicInfo{
		Namespace:   parts[0],
		GroupID:     parts[1],
		MessageType: parts[2],
		EdgeNodeID:  parts[3],
	}

	if len(parts) >= 5 {
		info.DeviceID = parts[4]
	}

	return info, nil
}

// IsSparkplugTopic checks if a topic is a Sparkplug B topic
func IsSparkplugTopic(topic string) bool {
	return strings.HasPrefix(topic, Namespace+"/")
}
