package cmd

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The OEE read-only MCP tools. Without a period they answer the last 24 hours.
// What the caller gives goes as it is: the server reads it by the plant's
// clock, and says what is wrong with it.

const (
	oeeFromHelp = "Start: now-7d, today, today-30d, 2026-11-10, \"2026-11-10 06:00\" or RFC3339 (optional: 24 h before the end)"
	oeeToHelp   = "End, written like from (optional: now). A bare date is that day's midnight, so the day itself is left out: to include 10 November give 2026-11-11"
)

func oeePeriod(args map[string]interface{}) (from, to string, err error) {
	from, to = strings.TrimSpace(strArg(args, "from")), strings.TrimSpace(strArg(args, "to"))
	switch {
	case to == "" && from == "":
		return "now-24h", "now", nil
	case to == "":
		return from, "now", nil
	case from != "":
		return from, to, nil
	}
	if t, err := time.Parse(time.RFC3339, to); err == nil {
		return t.Add(-24 * time.Hour).Format(time.RFC3339), to, nil
	}
	if t, err := time.Parse(time.DateOnly, to); err == nil {
		return t.AddDate(0, 0, -1).Format(time.DateOnly), to, nil
	}
	return "", "", fmt.Errorf("from is required when to is %q", to)
}

// oeeToolRequest builds the API path and query for an OEE tool. history and
// by-shift take an optional profile (none: the whole plant); loss tree and
// reliability need one.
func oeeToolRequest(name string, args map[string]interface{}) (string, url.Values, error) {
	profileID := intArg(args, "profile_id")
	from, to, err := oeePeriod(args)
	if err != nil {
		return "", nil, err
	}
	q := url.Values{}
	q.Set("from", from)
	q.Set("to", to)
	switch name {
	case "get_oee_history", "get_oee_by_shift":
		if profileID > 0 {
			q.Set("profile_id", strconv.Itoa(profileID))
		}
		if name == "get_oee_by_shift" {
			return "/api/oee/by-shift", q, nil
		}
		if b := strArg(args, "bucket"); b != "" {
			q.Set("bucket", b)
		}
		return "/api/oee/history-v2", q, nil
	case "get_loss_tree":
		if profileID <= 0 {
			return "", nil, fmt.Errorf("profile_id is required")
		}
		q.Set("profile_id", strconv.Itoa(profileID))
		return "/api/oee/loss-tree", q, nil
	case "get_oee_reliability":
		if profileID <= 0 {
			return "", nil, fmt.Errorf("profile_id is required")
		}
		return fmt.Sprintf("/api/oee/profiles/%d/reliability", profileID), q, nil
	}
	return "", nil, fmt.Errorf("unknown OEE tool %s", name)
}
