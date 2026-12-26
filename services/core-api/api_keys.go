package main

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/apikeys"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// warnOfExpiringKeys announces the API keys about to end.
func warnOfExpiringKeys(ctx context.Context, db *sql.DB) {
	n, err := apikeys.Warn(ctx, db, func(ctx context.Context, org int) *time.Location {
		return orgzone.Load(ctx, db, org).Location(0, time.Local)
	}, func(ctx context.Context, n *apikeys.Notice) error {
		return sendNotice(ctx, db, &notice{OrgID: n.OrgID, UserIDs: n.UserIDs, Channels: []string{"email", "push"}, Subject: n.Subject(), Body: n.Body()})
	})
	if err != nil {
		log.Printf("[API-KEYS] notice of the expiry: %v", err)
	}
	if n > 0 {
		log.Printf("[API-KEYS] %d notices of keys about to expire sent", n)
	}
}
