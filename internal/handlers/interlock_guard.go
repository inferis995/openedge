package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/sequences"
)

// Every platform write passes the interlocks (internal/sequences,
// docs/modules/SEQUENCES.md) before it is published to the driver: the tag
// write behind the screens, the API, the CLI and MCP; i3X; a recipe load and
// a batch download; and core-api's own path (rules, sequences, interlock
// trips, the namespace's _set, MQTT, schedules and scenes). A write an
// interlock refuses is answered 409 with code interlock_blocked, naming the
// interlock and the failing condition. The check sits next to the scaling in
// each publisher; a test (internal/sequences) fails when a file that
// publishes a value on cmd/write does not call it.

// InterlockGuard checks a write of value to a tag; nil allows it. core-api
// sets it to the sequences engine's check at start; unset, nothing is
// checked (a service that has no engine).
var InterlockGuard func(ctx context.Context, tagID int, value interface{}, source string) error

// CheckInterlocks is the interlock check of a write, for every publisher.
func CheckInterlocks(ctx context.Context, tagID int, value interface{}, source string) error {
	if InterlockGuard == nil {
		return nil
	}
	return InterlockGuard(ctx, tagID, value, source)
}

// writeSource names the person writing from the API, for the interlock's log.
func writeSource(c *gin.Context, via string) string {
	if user, _ := middleware.GetUserID(c); user > 0 {
		return fmt.Sprintf("%s:user-%d", via, user)
	}
	return via
}

// interlockRefused answers a write an interlock refused: 409, code
// interlock_blocked, the interlock and the condition.
func interlockRefused(c *gin.Context, err error) {
	var b *sequences.BlockedError
	if errors.As(err, &b) {
		c.JSON(http.StatusConflict, gin.H{"error": b.Error(), "code": sequences.CodeBlocked, "message": b.Error(),
			"interlock_id": b.InterlockID, "interlock": b.Interlock, "condition": b.Condition, "reason": b.Reason})
		return
	}
	c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": sequences.CodeBlocked, "message": err.Error()})
}

type writeSourceKey struct{}

// WithWriteSource names who writes through WriteTagValues (a schedule, a
// scene, a batch), for the interlocks' log; WriteSourceFrom reads it back.
func WithWriteSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, writeSourceKey{}, source)
}

// WriteSourceFrom is the source WithWriteSource set, or def.
func WriteSourceFrom(ctx context.Context, def string) string {
	if s, ok := ctx.Value(writeSourceKey{}).(string); ok && s != "" {
		return s
	}
	return def
}
