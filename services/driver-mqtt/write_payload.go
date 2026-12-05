package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// writePayload is what a write publishes for a tag.
//
// It always published the bare value. A tag read out of a JSON payload
// ({"temp":21.5,"setpoint":40} with json_path "setpoint") was written as
// "42", which a device expecting the same JSON shape ignores, and every tag
// sharing that topic wrote the same bare value. With a json_path the value is
// now nested at that path ({"setpoint":42}); an array index in the path has
// no unambiguous write form and is refused.
func writePayload(value interface{}, dataType string, jsonPath *string) (string, error) {
	path := ""
	if jsonPath != nil {
		path = strings.TrimSpace(*jsonPath)
	}
	path = strings.TrimPrefix(strings.TrimPrefix(path, "$"), ".")
	if path == "" {
		return formatWriteValue(value, dataType), nil
	}
	typed, err := models.NormalizeWriteValue(value, dataType)
	if err != nil {
		return "", err
	}
	if f, ok := typed.(float64); ok && !strings.EqualFold(dataType, "REAL") && f == float64(int64(f)) {
		typed = int64(f) // 42, not 42.0, for an integer tag
	}
	segments := strings.Split(path, ".")
	var node interface{} = typed
	for i := len(segments) - 1; i >= 0; i-- {
		seg := segments[i]
		if seg == "" {
			return "", fmt.Errorf("json_path %q has an empty segment", path)
		}
		if _, err := strconv.Atoi(seg); err == nil {
			return "", fmt.Errorf("json_path %q goes through an array index: a write cannot address it", path)
		}
		node = map[string]interface{}{seg: node}
	}
	out, err := json.Marshal(node)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// writeTopicFor is the topic a write goes to: the tag's source topic plus
// the suffix (/set unless configured). A topic with a wildcard cannot be
// published to.
func writeTopicFor(sourceTopic, suffix string) (string, error) {
	if strings.ContainsAny(sourceTopic, "+#") {
		return "", fmt.Errorf("the tag's topic %q has a wildcard: there is no single topic to write to", sourceTopic)
	}
	if suffix == "" {
		suffix = "/set"
	}
	return sourceTopic + suffix, nil
}
