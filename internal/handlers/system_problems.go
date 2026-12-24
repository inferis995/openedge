package handlers

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/selfcheck"
)

// SystemProblemsResponse is what the server found wrong with itself.
type SystemProblemsResponse struct {
	Checks []selfcheck.Status `json:"checks"`
	// Recent are the latest problems that are over.
	Recent []selfcheck.Problem `json:"recent"`
}

// SystemProblems answers how the server's own checks stand.
//
// @Tags         System
// @Produce      json
// @Success      200  {object}  SystemProblemsResponse
// @Security     BearerAuth
// @Router       /system/problems [get]
// @Summary      The server's own checks: what is broken now, and what was.
func SystemProblems(w *selfcheck.Watcher, store *selfcheck.DBStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		out := SystemProblemsResponse{Checks: w.Status(), Recent: []selfcheck.Problem{}}
		recent, err := store.Recent(c.Request.Context(), 10)
		if err != nil {
			// The checks are in memory and still worth showing.
			log.Printf("[SELFCHECK] recent problems: %v", err)
		} else {
			out.Recent = recent
		}
		c.JSON(http.StatusOK, out)
	}
}
