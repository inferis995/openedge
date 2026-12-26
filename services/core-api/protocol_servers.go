package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/mqtt"
	"github.com/ralph/industrial-edge-middleware/internal/protocolserver"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
)

// OpenEdge as a BACnet/IP device and an OPC UA server
// (docs/modules/PROTOCOL_SERVERS.md): the configuration API, and the
// endpoint services/protocol-server hands its clients' writes to. Those
// writes take the platform's own path, sendWrite: the gateway must take
// writes, the value is scaled, a signature-protected tag is refused, the
// interlocks are checked, and the write is audited as bacnet-server:org-N or
// opcua-server:org-N.
func registerProtocolServers(router *gin.Engine, database *sql.DB, mqttClient *mqtt.Client, redisClient *redis.Client) {
	h := &handlers.ProtocolServersHandler{DB: database}
	if redisClient != nil {
		h.Status = func(_ context.Context, orgID int) (string, error) {
			return redisClient.Get(protocolserver.StatusKey(orgID))
		}
	}
	admin := middleware.RequireRole(models.RoleAdmin)

	psGrp := router.Group("/api/protocol-servers", middleware.GlobalRateLimit())
	psGrp.Use(middleware.RequireAuth, middleware.OrganizationContext())
	{
		psGrp.GET("/settings", h.GetSettings)
		psGrp.PUT("/settings", admin, h.PutSettings)
		psGrp.GET("/status", h.GetStatus)
		psGrp.GET("/points", h.ListPoints)
		psGrp.POST("/points/generate", h.GeneratePoints)
		psGrp.PUT("/points", admin, h.SavePoints)
		psGrp.POST("/points/delete", admin, h.DeletePoints)
		psGrp.GET("/users", admin, h.ListUsers)
		psGrp.POST("/users", admin, h.SaveUser)
		psGrp.DELETE("/users/:userId", admin, h.DeleteUser)
		psGrp.GET("/certificates", admin, h.Certificates)
		psGrp.PUT("/certificates/:thumbprint", admin, h.DecideCertificate)
		psGrp.DELETE("/certificates/:thumbprint", admin, h.ForgetCertificate)
		psGrp.DELETE("/server-certificate", admin, h.ResetServerCertificate)
	}

	// The service's endpoint: no user, a shared token, and every write
	// checked against the configuration in the database.
	psInternal := router.Group("/api/protocol-servers/internal", middleware.GlobalRateLimit(), handlers.RequireProtocolServerToken())
	{
		psInternal.POST("/write", func(c *gin.Context) { protocolServerWrite(c, database, mqttClient) })
	}
}

func protocolServerWrite(c *gin.Context, database *sql.DB, mqttClient *mqtt.Client) {
	var req protocolserver.WriteRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.OrgID <= 0 || req.TagID <= 0 || req.Value == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "org_id, tag_id and value are required"})
		return
	}
	via := req.Protocol + "-server"
	source := fmt.Sprintf("%s:org-%d", via, req.OrgID)
	target, err := protocolserver.CheckWrite(c.Request.Context(), database, &req)
	if err != nil {
		if !errors.Is(err, protocolserver.ErrWriteRefused) {
			log.Printf("[PROTOCOL-SERVERS] write check: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "write check failed"})
			return
		}
		audit.LogSystem(database, source, audit.Entry{Action: "tag.write", Success: false, Details: map[string]interface{}{
			"org_id": req.OrgID, "tag_id": req.TagID, "value": req.Value, "via": via, "client": req.Client, "error": err.Error()}})
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	if mqttClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the broker is not connected"})
		return
	}
	if err := sendWrite(database, mqttClient, writeTarget{ID: target.TagID, GatewayID: target.GatewayID, Code: target.Code,
		DataType: target.DataType}, req.Value, 0, via, req.OrgID, req.Client); err != nil {
		status, code, message := handlers.WriteProblem(err)
		if errors.Is(err, handlers.ErrNotConfirmed) {
			// The client must not hear that nothing was written.
			status = http.StatusGatewayTimeout
		}
		c.JSON(status, gin.H{"error": message, "code": code})
		return
	}
	c.JSON(http.StatusOK, gin.H{"written": true})
}
