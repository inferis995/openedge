package main

import (
	"context"
	"database/sql"
	"log"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/nis2reg"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The NIS2 registers of the Sicurezza OT pack (docs/modules/NIS2_REGISTERS.md):
// their routes behind the module, and the job of the reminders (on the
// active server, one message a day per organization at most).
func registerNIS2Registers(router *gin.Engine, database *sql.DB, rs *reports.Service, node *cluster.Node) {
	nis2reg.MustCatalog() // a wrong calendar stops the start, not a page
	st := &nis2reg.Store{DB: database}
	rh := &handlers.NIS2RegistersHandler{Store: st, Reports: rs}
	// The assessment's organization context, like the incidents: a consultant
	// assigned to the organization reaches the registers as a member of its
	// incident team only.
	nis2Reg := router.Group("/api/nis2-registers", middleware.GlobalRateLimit())
	nis2Reg.Use(middleware.RequireAuth, handlers.AssessmentOrgContext(&assessment.Store{DB: database}),
		middleware.RequireModule(database, modules.NIS2Registers))
	{
		nis2Reg.GET("/me", rh.Me)
		nis2Reg.GET("/meta", rh.Meta)
		nis2Reg.GET("/summary", rh.Summary)
		nis2Reg.GET("/deadlines", rh.Deadlines)
		nis2Reg.GET("/evidence", rh.Evidence)
		nis2Reg.GET("/settings", rh.GetSettings)
		nis2Reg.PUT("/settings", rh.PutSettings)

		nis2Reg.GET("/duties", rh.Duties)
		nis2Reg.PUT("/duties/:key/:occurrence", rh.PutDuty)
		nis2Reg.POST("/duties/:key/:occurrence/receipts", rh.AddReceipt)
		nis2Reg.GET("/duties/:key/:occurrence/receipts/:id", rh.GetReceipt)
		nis2Reg.DELETE("/duties/:key/:occurrence/receipts/:id", rh.DeleteReceipt)
		nis2Reg.POST("/changes", rh.AddChange)
		nis2Reg.DELETE("/changes/:key/:occurrence", rh.DeleteChange)
		nis2Reg.GET("/custom-duties", rh.CustomDuties)
		nis2Reg.POST("/custom-duties", rh.SaveCustomDuty)
		nis2Reg.PUT("/custom-duties/:id", rh.SaveCustomDuty)
		nis2Reg.DELETE("/custom-duties/:id", rh.DeleteCustomDuty)

		nis2Reg.GET("/documents", rh.Documents)
		nis2Reg.POST("/documents", rh.SaveDocument)
		nis2Reg.GET("/documents/:id", rh.Document)
		nis2Reg.PUT("/documents/:id", rh.SaveDocument)
		nis2Reg.DELETE("/documents/:id", rh.DeleteDocument)
		nis2Reg.POST("/documents/:id/versions", rh.SaveVersion)
		nis2Reg.PUT("/documents/:id/versions/:vid", rh.SaveVersion)
		nis2Reg.DELETE("/documents/:id/versions/:vid", rh.DeleteVersion)
		nis2Reg.POST("/documents/:id/versions/:vid/file", rh.PutVersionFile)
		nis2Reg.GET("/documents/:id/versions/:vid/file", rh.GetVersionFile)
		nis2Reg.POST("/documents/:id/versions/:vid/approve", rh.ApproveVersion)

		nis2Reg.GET("/suppliers", rh.Suppliers)
		nis2Reg.POST("/suppliers", rh.SaveSupplier)
		nis2Reg.GET("/suppliers/export", rh.ExportSuppliers)
		nis2Reg.POST("/suppliers/import", rh.ImportSuppliers)
		nis2Reg.GET("/suppliers/:id", rh.Supplier)
		nis2Reg.PUT("/suppliers/:id", rh.SaveSupplier)
		nis2Reg.DELETE("/suppliers/:id", rh.DeleteSupplier)
		nis2Reg.POST("/suppliers/:id/reviews", rh.AddReview)

		nis2Reg.GET("/training", rh.Trainings)
		nis2Reg.POST("/training", rh.SaveTraining)
		nis2Reg.GET("/training/coverage", rh.Coverage)
		nis2Reg.PUT("/training/:id", rh.SaveTraining)
		nis2Reg.DELETE("/training/:id", rh.DeleteTraining)
		nis2Reg.POST("/training/:id/files", rh.AddTrainingFile)
		nis2Reg.GET("/training/:id/files/:fid", rh.GetTrainingFile)
		nis2Reg.DELETE("/training/:id/files/:fid", rh.DeleteTrainingFile)

		nis2Reg.GET("/services", rh.Services)
		nis2Reg.POST("/services", rh.SaveService)
		nis2Reg.GET("/services/export", rh.ExportServices)
		nis2Reg.PUT("/services/:id", rh.SaveService)
		nis2Reg.DELETE("/services/:id", rh.DeleteService)

		nis2Reg.GET("/report.pdf", rh.Report)
		nis2Reg.POST("/report", rh.ArchiveReport)
	}

	go nis2Every(database, node, "nis2-registers", envDuration("OPENEDGE_NIS2_REGISTERS_TICK", 10*time.Minute), func(ctx context.Context) {
		res, err := st.RunReminders(ctx, modules.OrgsWithout(ctx, database, modules.NIS2Registers), func(ctx context.Context, r *nis2reg.Reminder) error {
			return nis2Send(ctx, database, &nis2Message{OrgID: r.OrgID, UserIDs: r.UserIDs, Channels: r.Channels, Subject: r.Subject(), Body: r.Body(), Urgent: r.Urgent()})
		})
		if err != nil {
			log.Printf("[NIS2] registers' reminders: %v", err)
		} else if res.Sent > 0 {
			log.Printf("[NIS2] %d reminders of the registers sent", res.Sent)
		}
	})
}
