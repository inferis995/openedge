package main

import (
	"context"
	"testing"
)

func TestCloudCommandOrgFromLegacyTopic(t *testing.T) {
	ctx := context.Background()
	cases := map[string]int{
		"cmd/7/site/area/gw/tag": 7,
		"cmd/x/site/area/gw/tag": 0,
		"cmd/7/site":             0, // not a full legacy topic
		"cmd/write/result/3":     0, // a result, not a command
		"sys/write/7/a/b/c/d":    0,
		"cmd":                    0,
	}
	for topic, want := range cases {
		// db is not reached for these topics.
		if got := cloudCommandOrg(ctx, nil, topic); got != want {
			t.Errorf("%s: org %d, want %d", topic, got, want)
		}
	}
}

func TestOrgInList(t *testing.T) {
	if !orgInList("3, 1,7", 7) || orgInList("", 7) || orgInList("17", 7) {
		t.Error("orgInList")
	}
}
