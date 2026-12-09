package main

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The Assessment module of the Sicurezza OT pack (docs/modules/ASSESSMENT.md):
// NIS2 and IEC 62443 assessments, remediation actions, the assessors of an
// organization. The catalogs are loaded and checked at start-up: a catalog
// that does not validate stops the server here rather than an interview
// later. An assessor assigned to another organization works in it through
// these routes only (handlers.AssessmentOrgContext).
func registerAssessment(router *gin.Engine, database *sql.DB, rs *reports.Service) {
	assessment.MustLoad()
	st := &assessment.Store{DB: database}
	ah := &handlers.AssessmentHandler{Store: st, Reports: rs}
	admin := middleware.RequireRole(models.RoleAdmin)

	asm := router.Group("/api/assessments", middleware.GlobalRateLimit())
	asm.Use(middleware.RequireAuth, handlers.AssessmentOrgContext(st), middleware.RequireModule(database, modules.Assessment))
	{
		asm.GET("/me", ah.Me)
		asm.GET("/frameworks", ah.Frameworks)
		asm.GET("/frameworks/:key", ah.Framework)
		asm.GET("/dashboard", ah.Dashboard)
		asm.GET("/snapshots/verify", ah.VerifyChain)
		// Who runs the organization's assessments: administrators assign.
		asm.GET("/assignments", ah.ListAssignments)
		asm.POST("/assignments", admin, ah.Assign)
		asm.DELETE("/assignments/:user_id", admin, ah.Unassign)
		asm.GET("/custom-questions", ah.ListCustom)
		asm.POST("/custom-questions", ah.SaveCustom)
		asm.PUT("/custom-questions/:cid", ah.SaveCustom)
		asm.DELETE("/custom-questions/:cid", ah.DeleteCustom)
		// Remediation actions: assessors and administrators manage them,
		// the owner of an action moves its status.
		asm.GET("/people", ah.People)
		asm.GET("/actions", ah.ListActions)
		asm.POST("/actions", ah.CreateAction)
		asm.PUT("/actions/:aid", ah.UpdateAction)
		asm.DELETE("/actions/:aid", ah.DeleteAction)
		// The assessments: everybody in the organization reads, the
		// store lets only administrators and assigned assessors write.
		asm.GET("", ah.List)
		asm.POST("", ah.Create)
		asm.GET("/:id", ah.Get)
		asm.PUT("/:id", ah.Update)
		asm.DELETE("/:id", admin, ah.Delete)
		asm.GET("/:id/interview", ah.Interview)
		asm.PUT("/:id/answers", ah.SaveAnswers)
		asm.GET("/:id/score", ah.Score)
		asm.GET("/:id/gaps", ah.Gaps)
		asm.POST("/:id/actions", ah.ActionsFromGaps)
		asm.GET("/:id/comments", ah.ListComments)
		asm.POST("/:id/comments", ah.AddComment)
		asm.GET("/:id/evidence", ah.ListEvidence)
		asm.POST("/:id/evidence", ah.AddEvidence)
		asm.GET("/:id/evidence/:eid", ah.GetEvidence)
		asm.DELETE("/:id/evidence/:eid", ah.DeleteEvidence)
		asm.POST("/:id/submit", ah.Transition("submit"))
		asm.POST("/:id/reopen", ah.Transition("reopen"))
		asm.POST("/:id/freeze", ah.Freeze)
		asm.POST("/:id/reassess", ah.Transition("reassess"))
		asm.GET("/:id/delta", ah.Delta)
		asm.GET("/:id/snapshot", ah.Snapshot)
		asm.GET("/:id/report.pdf", ah.Report)
		asm.POST("/:id/report", ah.ArchiveReport)
		asm.GET("/:id/export.csv", ah.Export("csv"))
		asm.GET("/:id/export.xlsx", ah.Export("xlsx"))
		asm.GET("/:id/export.json", ah.Export("json"))
	}
}
