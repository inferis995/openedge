package handlers

import (
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/middleware"
)

// ReorderTagsRequest defines the payload for reordering tags
type ReorderTagsRequest struct {
	TagIDs []int `json:"tag_ids" binding:"required"`
}

// ReorderTags updates the sort_order of tags based on the provided list order
// PUT /api/tags/reorder
func (h *TagsHandler) ReorderTags(c *gin.Context) {
	var req ReorderTagsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// A global admin with no organization selected orders any tag, everyone
	// else their organization's.
	orgFilter := middleware.GetOrgFilterForQuery(c)

	tx, err := h.db.Begin()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to begin transaction"})
		return
	}
	defer tx.Rollback()

	// Update sort_order for each tag based on its index in the list
	stmt, err := tx.PrepareContext(c.Request.Context(), `UPDATE tags SET sort_order = $1 WHERE id = $2
		AND ($3::int IS NULL OR gateway_id IN (
			SELECT g.id FROM gateways g JOIN areas a ON a.id = g.area_id JOIN sites s ON s.id = a.site_id
			WHERE s.org_id = $3))`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to prepare statement"})
		return
	}
	defer stmt.Close()

	for i, id := range req.TagIDs {
		// Use index as sort_order (float)
		order := float64(i)
		res, err := stmt.ExecContext(c.Request.Context(), order, id, orgFilter)
		if err != nil {
			log.Printf("Failed to update sort_order for tag %d: %v", id, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update tag order"})
			return
		}
		// Nothing is reordered when one of the tags is not there: the list the
		// caller works on is stale, or not theirs.
		if n, _ := res.RowsAffected(); n == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("Tag %d not found", id)})
			return
		}
	}

	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit transaction"})
		return
	}

	// Notify clients via MQTT/Redis if needed (optional for ordering)
	// h.publishConfigUpdate()

	c.JSON(http.StatusOK, gin.H{"message": "Tags reordered successfully"})
}
