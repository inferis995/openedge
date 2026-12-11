package handlers

import (
	"reflect"
	"testing"
)

func TestPostRestoreContainers(t *testing.T) {
	t.Setenv("OPENEDGE_RESTORE_CONTAINERS", "")
	got := postRestoreContainers()
	if got[len(got)-1] != "openedge-core-api" {
		t.Fatalf("core-api must restart last: %v", got)
	}
	for _, n := range got {
		if len(n) < 9 || n[:9] != "openedge-" {
			t.Fatalf("container %q is not a stack container (docker-compose.yml container_name)", n)
		}
	}
	t.Setenv("OPENEDGE_RESTORE_CONTAINERS", " db , cache,,api ")
	if got := postRestoreContainers(); !reflect.DeepEqual(got, []string{"db", "cache", "api"}) {
		t.Fatalf("override: %v", got)
	}
}
