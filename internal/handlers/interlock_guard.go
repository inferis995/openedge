package handlers

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// Every platform write passes the interlocks (internal/sequences,
// docs/modules/SEQUENCES.md) before it is given to the driver: Writer.Send
// checks them, and nothing else publishes a write (a test in
// internal/commands says so). A write an interlock refuses is answered 409
// with code interlock_blocked, naming the interlock and the failing
// condition.

// InterlockGuard checks a write of value to a tag; nil allows it. core-api
// sets it to the sequences engine's check at start; unset, nothing is
// checked (a service that has no engine).
var InterlockGuard func(ctx context.Context, tagID int, value interface{}, source string) error

// CheckInterlocks is the interlock check of a write.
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
