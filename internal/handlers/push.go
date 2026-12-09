package handlers

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/push"
)

// PushHandler is the signed-in user's Web Push API (docs/modules/MOBILE.md): the
// server's public key, the user's devices, their preferences and a test.
// Every call is about the caller's own subscriptions; there is no way to
// read or change another user's.
type PushHandler struct{ svc *push.Service }

func NewPushHandler(svc *push.Service) *PushHandler { return &PushHandler{svc: svc} }

func (h *PushHandler) user(c *gin.Context) (int, bool) {
	id, ok := middleware.GetUserID(c)
	if !ok || id <= 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "no user in the session"})
		return 0, false
	}
	return id, true
}

// requireEnabled answers 503 with the reason when push is off.
func (h *PushHandler) requireEnabled(c *gin.Context) bool {
	if h.svc.Enabled() {
		return true
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": h.svc.DisabledReason(), "code": "push_disabled"})
	return false
}

// Config handles GET /api/push/config: whether push is on and the key to
// subscribe with.
func (h *PushHandler) Config(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"enabled":    h.svc.Enabled(),
		"public_key": h.svc.PublicKey(),
		"reason":     h.svc.DisabledReason(),
	})
}

// List handles GET /api/push/subscriptions: the caller's devices.
func (h *PushHandler) List(c *gin.Context) {
	uid, ok := h.user(c)
	if !ok {
		return
	}
	subs, err := h.svc.List(c.Request.Context(), uid)
	if err != nil {
		log.Printf("[PUSH] list: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list devices"})
		return
	}
	c.JSON(http.StatusOK, subs)
}

// Subscribe handles POST /api/push/subscriptions with the browser's
// PushSubscription.toJSON() and a device name.
func (h *PushHandler) Subscribe(c *gin.Context) {
	uid, ok := h.user(c)
	if !ok || !h.requireEnabled(c) {
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		DeviceName string `json:"device_name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {endpoint, keys: {p256dh, auth}, device_name}"})
		return
	}
	id, err := h.svc.Subscribe(c.Request.Context(), uid, &push.Subscription{
		Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth,
		DeviceName: req.DeviceName, UserAgent: c.Request.UserAgent(),
	})
	switch {
	case errors.Is(err, push.ErrTooManyDevices):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	case err != nil && isValidationError(err):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case err != nil:
		log.Printf("[PUSH] subscribe: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to store the subscription"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

// isValidationError tells a refused subscription from a database failure:
// Validate's errors name the field.
func isValidationError(err error) bool {
	var v *push.ValidationError
	return errors.As(err, &v)
}

// Unsubscribe handles DELETE /api/push/subscriptions/:id.
func (h *PushHandler) Unsubscribe(c *gin.Context) {
	uid, ok := h.user(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	found, err := h.svc.Unsubscribe(c.Request.Context(), uid, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove the device"})
		return
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "device not found"})
		return
	}
	c.Status(http.StatusNoContent)
}

// UnsubscribeEndpoint handles POST /api/push/unsubscribe {endpoint}: the
// device signing out removes itself without knowing its id.
func (h *PushHandler) UnsubscribeEndpoint(c *gin.Context) {
	uid, ok := h.user(c)
	if !ok {
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "body: {endpoint}"})
		return
	}
	found, err := h.svc.UnsubscribeEndpoint(c.Request.Context(), uid, req.Endpoint)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove the device"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"removed": found})
}

// Test handles POST /api/push/test {id?}: a test notification to the
// caller's devices (or one of them), whatever the preferences.
func (h *PushHandler) Test(c *gin.Context) {
	uid, ok := h.user(c)
	if !ok || !h.requireEnabled(c) {
		return
	}
	var req struct {
		ID int64 `json:"id"`
	}
	_ = c.ShouldBindJSON(&req)
	res, err := h.svc.SendTest(c.Request.Context(), uid, req.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to send"})
		return
	}
	if len(res) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "no device to send to: enable notifications on this device first"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"results": res})
}

// GetPreferences handles GET /api/push/preferences.
func (h *PushHandler) GetPreferences(c *gin.Context) {
	uid, ok := h.user(c)
	if !ok {
		return
	}
	p, err := h.svc.GetPreferences(c.Request.Context(), uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read the preferences"})
		return
	}
	c.JSON(http.StatusOK, p)
}

// PutPreferences handles PUT /api/push/preferences.
func (h *PushHandler) PutPreferences(c *gin.Context) {
	uid, ok := h.user(c)
	if !ok {
		return
	}
	var p push.Preferences
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid preferences"})
		return
	}
	if err := p.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	saved, err := h.svc.SetPreferences(c.Request.Context(), uid, &p)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save the preferences"})
		return
	}
	c.JSON(http.StatusOK, saved)
}
