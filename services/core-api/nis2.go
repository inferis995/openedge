package main

import (
	"context"
	"database/sql"
	"log"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
	"github.com/ralph/industrial-edge-middleware/internal/siem"
	"github.com/ralph/industrial-edge-middleware/internal/version"
)

// The NIS2 incidents and the SIEM export of the Sicurezza OT pack
// (docs/modules/NIS2_INCIDENTS.md, docs/modules/SIEM.md): their routes, each group behind
// its module, and their jobs:
//
//   - incident deadlines: the security contacts are warned before each
//     reporting deadline and when one passes (on the active server, one
//     server a tick);
//   - SIEM sender: every server drains the queues, one sender per
//     destination (an advisory lock each), so a balancer's servers share
//     the work and a failed server's destinations are taken over.
func registerNIS2(router *gin.Engine, database *sql.DB, rs *reports.Service, node *cluster.Node) {
	st := &nis2.Store{DB: database}
	ih := &handlers.IncidentsHandler{Store: st, Reports: rs}
	// The incident routes take the assessment's organization context: a
	// consultant assigned to the organization reaches them as a member of
	// its incident team only (the store decides), never with its home role.
	nis2Inc := router.Group("/api/incidents", middleware.GlobalRateLimit())
	nis2Inc.Use(middleware.RequireAuth, handlers.AssessmentOrgContext(&assessment.Store{DB: database}),
		middleware.RequireModule(database, modules.NIS2Incidents))
	{
		nis2Inc.GET("/me", ih.Me)
		nis2Inc.GET("/meta", ih.Meta)
		nis2Inc.GET("/settings", ih.GetSettings)
		nis2Inc.PUT("/settings", ih.PutSettings)
		nis2Inc.GET("/team", ih.Team)
		nis2Inc.PUT("/team/:user_id", ih.SetTeam)
		nis2Inc.DELETE("/team/:user_id", ih.RemoveTeam)
		nis2Inc.GET("/people", ih.People)
		nis2Inc.GET("/kpis", ih.KPIs)
		nis2Inc.POST("/significance/suggest", ih.Suggest)
		nis2Inc.POST("/from-alarm", ih.FromAlarm)
		nis2Inc.GET("", ih.List)
		nis2Inc.POST("", ih.Create)
		nis2Inc.GET("/:id", ih.Get)
		nis2Inc.PUT("/:id", ih.Update)
		nis2Inc.DELETE("/:id", ih.Delete)
		nis2Inc.PUT("/:id/significance", ih.Significance)
		nis2Inc.POST("/:id/intermediate-request", ih.IntermediateRequest)
		nis2Inc.GET("/:id/timeline", ih.Timeline)
		nis2Inc.POST("/:id/timeline", ih.AddEvent)
		nis2Inc.GET("/:id/evidence", ih.ListEvidence)
		nis2Inc.POST("/:id/evidence", ih.AddEvidence)
		nis2Inc.GET("/:id/evidence/:eid", ih.GetEvidence)
		nis2Inc.DELETE("/:id/evidence/:eid", ih.DeleteEvidence)
		nis2Inc.GET("/:id/actions", ih.ListActions)
		nis2Inc.POST("/:id/actions", ih.SaveAction)
		nis2Inc.PUT("/:id/actions/:aid", ih.SaveAction)
		nis2Inc.DELETE("/:id/actions/:aid", ih.DeleteAction)
		nis2Inc.GET("/:id/drafts/:stage", ih.Draft)
		nis2Inc.GET("/:id/drafts/:stage/report.pdf", ih.DraftPDF)
		nis2Inc.POST("/:id/drafts/:stage/archive", ih.ArchiveDraft)
		nis2Inc.GET("/:id/reports", ih.ListReports)
		nis2Inc.POST("/:id/reports", ih.Submit)
		nis2Inc.GET("/:id/reports/:rid", ih.GetReport)
		nis2Inc.GET("/:id/reports/:rid/report.pdf", ih.ReportPDF)
		nis2Inc.GET("/:id/export.json", ih.Export)
	}

	sender := &siem.Sender{DB: database, Version: version.Get().Version}
	sh := &handlers.SIEMHandler{Store: &siem.Store{DB: database}, Sender: sender}
	siemRoutes := router.Group("/api/siem", middleware.GlobalRateLimit())
	siemRoutes.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.SIEMExport),
		middleware.RequireRole(models.RoleAdmin))
	{
		siemRoutes.GET("/meta", sh.Meta)
		siemRoutes.GET("/destinations", sh.List)
		siemRoutes.POST("/destinations", sh.Save)
		siemRoutes.GET("/destinations/:id", sh.Get)
		siemRoutes.PUT("/destinations/:id", sh.Save)
		siemRoutes.DELETE("/destinations/:id", sh.Delete)
		siemRoutes.POST("/destinations/:id/test", sh.Test)
		siemRoutes.POST("/destinations/:id/retry", sh.Retry)
		siemRoutes.POST("/destinations/:id/purge", sh.Purge)
	}

	bg.Loop(context.Background(), "siem", func(ctx context.Context) { sender.Run(ctx, envDuration("OPENEDGE_SIEM_TICK", time.Second)) })
	go nis2Every(database, node, "nis2-deadlines", envDuration("OPENEDGE_NIS2_TICK", time.Minute), func(ctx context.Context) {
		res, err := st.RunDeadlines(ctx, modules.OrgsWithout(ctx, database, modules.NIS2Incidents), func(ctx context.Context, al *nis2.Alert) error {
			return nis2Notify(ctx, database, al)
		})
		if err != nil {
			log.Printf("[NIS2] deadlines: %v", err)
		} else if res.Sent > 0 {
			log.Printf("[NIS2] %d deadline warnings sent", res.Sent)
		}
	})
}

// nis2Every runs a job on the active server, one server a tick.
func nis2Every(db *sql.DB, node *cluster.Node, name string, period time.Duration, fn func(context.Context)) {
	t := time.NewTicker(period)
	defer t.Stop()
	for range t.C {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		active := true
		if node != nil {
			role, err := node.Observe(ctx)
			active = err == nil && role != cluster.Standby
		}
		if active {
			if _, err := cluster.Exclusive(ctx, db, name, func(ctx context.Context) {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[NIS2] %s: %v", name, r)
					}
				}()
				fn(ctx)
			}); err != nil {
				log.Printf("[NIS2] %s: %v", name, err)
			}
		}
		cancel()
	}
}

// nis2Notify sends an incident's deadline warning.
func nis2Notify(ctx context.Context, db *sql.DB, al *nis2.Alert) error {
	return nis2Send(ctx, db, &nis2Message{OrgID: al.OrgID, UserIDs: al.UserIDs, Channels: al.Channels, Subject: al.Subject(), Body: al.Body(), Urgent: al.Threshold <= 1})
}

// nis2Message is a warning of the incidents or of the registers.
type nis2Message struct {
	OrgID         int
	UserIDs       []int
	Channels      []string
	Subject, Body string
	Urgent        bool
}

// nis2Send sends a warning: by email to the people it names (the
// platform's SMTP relay), and through the channels the organization chose
// (Web Push to the contacts' phones; Telegram, Slack, Teams, PagerDuty as
// configured in Impostazioni › Notifiche). A channel not configured is no
// error; the others' errors are returned.
func nis2Send(ctx context.Context, db *sql.DB, m *nis2Message) error {
	want := map[string]bool{}
	for _, c := range m.Channels {
		want[c] = true
	}
	var errs []string
	if want["email"] && len(m.UserIDs) > 0 && notifications.SMTPConfigured(db) {
		var to []string
		rows, err := db.QueryContext(ctx, `SELECT email FROM users WHERE id = ANY($1) AND COALESCE(email, '') <> ''`, pq.Array(m.UserIDs))
		if err == nil {
			for rows.Next() {
				var e string
				if rows.Scan(&e) == nil {
					to = append(to, e)
				}
			}
			_ = rows.Close()
		}
		if len(to) > 0 {
			if err := notifications.SendMail(ctx, db, to, "OpenEdge · "+m.Subject, m.Body, nil); err != nil {
				errs = append(errs, "email: "+err.Error())
			}
		}
	}
	var chans []string
	for _, c := range []string{"push", "telegram", "slack", "teams", "pagerduty"} {
		if want[c] {
			chans = append(chans, c)
		}
	}
	if len(chans) > 0 && notifDispatcher != nil {
		sev := "warning"
		if m.Urgent {
			sev = "critical"
		}
		err := notifDispatcher.Escalate(ctx, &notifications.Event{TagAlias: m.Subject, Severity: sev, Status: "ACTIVE",
			Description: m.Body, OccurredAt: time.Now().UTC(), OrgID: m.OrgID, Channels: chans, UserIDs: m.UserIDs})
		if err != nil {
			for _, part := range strings.Split(err.Error(), "; ") {
				if !strings.Contains(part, "not configured") && !strings.Contains(part, "no such channel") {
					errs = append(errs, part)
				}
			}
		}
	}
	if len(errs) > 0 {
		return &nis2NotifyError{msg: strings.Join(errs, "; ")}
	}
	return nil
}

type nis2NotifyError struct{ msg string }

func (e *nis2NotifyError) Error() string { return e.msg }
