package handlers

import (
	"context"
	"testing"
)

func TestCheckForwardHost(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []string{"localhost", "127.0.0.1", "169.254.169.254", "", "a b", "host:1883"} {
		if err := checkForwardHost(ctx, nil, bad, 1883); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := checkForwardHost(ctx, nil, "192.168.1.30", 8883); err != nil {
		t.Errorf("a LAN broker refused: %v", err)
	}
	if err := checkForwardHost(ctx, nil, "192.168.1.30", 70000); err == nil {
		t.Error("port 70000 accepted")
	}
}
