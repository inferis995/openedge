package main

import (
	"testing"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/tagaddr"
)

// The demo plant is one the platform takes: each gateway's connection and
// each tag's address are checked as when they are saved.
func TestTheDemoPlantIsAccepted(t *testing.T) {
	for _, g := range gateways {
		if err := tagaddr.CheckConnection(g.driver, g.conn); err != nil {
			t.Errorf("%s: %v", g.name, err)
		}
		for _, s := range g.tags {
			if err := tagaddr.Check(tagaddr.Gateway{Driver: g.driver}, &models.Tag{Code: s.code, Alias: s.alias, DataType: s.dataType}); err != nil {
				t.Errorf("%s, %s: %v", g.name, s.alias, err)
			}
		}
	}
}
