package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/alarms"
	"github.com/ralph/industrial-edge-middleware/internal/audit/record"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/bg"
	"github.com/ralph/industrial-edge-middleware/internal/cluster"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/chain"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/haccp"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/retention"
	_ "github.com/ralph/industrial-edge-middleware/internal/compliance/validation" // the validation pack as a signable record
	"github.com/ralph/industrial-edge-middleware/internal/handlers"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/redis"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// The Compliance pack (docs/modules/COMPLIANCE.md): the tamper-evident audit trail,
// retention and integrity proofs (data_integrity), electronic signatures
// and the account policy (esignature), HACCP. Its routes, each group
// behind its module, and its jobs, on the active server only.

// haccpAlarmType is the alarm_type of a HACCP deviation's alarm.
const haccpAlarmType = "haccp_ccp"

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

func registerCompliance(router *gin.Engine, database *sql.DB, authService *auth.Service, rc *redis.Client) {
	sign := &esign.Service{DB: database, Auth: authService}
	sign.InstallPolicyHooks()
	handlers.Signatures = sign
	ret := &retention.Store{DB: database, ArchiveDir: os.Getenv("OPENEDGE_COMPLIANCE_ARCHIVE_DIR")}
	h := &handlers.ComplianceHandler{DB: database, Sign: sign, Retention: ret, AnchorDir: os.Getenv("OPENEDGE_AUDIT_ANCHOR_DIR")}
	hs := &haccp.Store{DB: database, Hooks: haccp.Hooks{Raise: raiseHACCPAlarm(database), Clear: clearHACCPAlarm(database), Current: haccpCurrent(rc)}}
	hh := &handlers.HACCPHandler{Store: hs}
	admin := middleware.RequireRole(models.RoleAdmin)

	auditGrp := router.Group("/api/compliance/audit", middleware.GlobalRateLimit())
	auditGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.DataIntegrity))
	{
		// Reading the trail is an auditor's job: administrators and users
		// with the audit permission.
		viewAudit := middleware.RequirePermission(database, middleware.PermViewAudit)
		auditGrp.GET("/records", viewAudit, h.AuditRecords)
		auditGrp.GET("/export", viewAudit, h.AuditExport)
		auditGrp.GET("/status", viewAudit, h.AuditStatus)
		auditGrp.POST("/verify", viewAudit, h.AuditVerify)
		auditGrp.GET("/anchors", viewAudit, h.AuditAnchors)
		auditGrp.POST("/anchors", admin, h.AuditAnchorNow)
		auditGrp.GET("/signing-key", h.SigningKey)
	}
	retGrp := router.Group("/api/compliance/retention", middleware.GlobalRateLimit())
	retGrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.DataIntegrity), admin)
	{
		retGrp.GET("/policies", h.Policies)
		retGrp.POST("/policies", h.SavePolicy)
		retGrp.PUT("/policies/:id", h.SavePolicy)
		retGrp.DELETE("/policies/:id", h.DeletePolicy)
		retGrp.POST("/policies/:id/run", h.RunPolicy)
		retGrp.GET("/holds", h.Holds)
		retGrp.POST("/holds", h.CreateHold)
		retGrp.POST("/holds/:id/release", h.ReleaseHold)
		retGrp.GET("/tag-groups", h.TagGroups)
		retGrp.POST("/tag-groups", h.SaveTagGroup)
		retGrp.PUT("/tag-groups/:id", h.SaveTagGroup)
		retGrp.DELETE("/tag-groups/:id", h.DeleteTagGroup)
		retGrp.GET("/archives", h.Archives)
		retGrp.GET("/archives/:id/download", h.ArchiveDownload)
		retGrp.GET("/archives/:id/verify", h.ArchiveVerify)
		retGrp.POST("/archives/verify", h.ArchiveVerifyUpload)
	}
	integrity := router.Group("/api/compliance/integrity", middleware.GlobalRateLimit())
	integrity.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.DataIntegrity))
	{
		integrity.GET("/proofs", middleware.RequirePermission(database, middleware.PermViewAudit), h.Proofs)
		integrity.POST("/proofs", admin, h.ComputeProofs)
		integrity.POST("/proofs/:id/verify", middleware.RequirePermission(database, middleware.PermViewAudit), h.VerifyProof)
	}
	pack := router.Group("/api/compliance/validation-pack", middleware.GlobalRateLimit())
	pack.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.DataIntegrity), admin)
	{
		pack.GET("", h.ValidationPack)
	}

	sigs := router.Group("/api/compliance/signatures", middleware.GlobalRateLimit())
	sigs.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ESignature))
	{
		sigs.GET("", h.ListSignatures)
		sigs.GET("/export.csv", h.ExportSignatures)
		sigs.GET("/:id", h.GetSignature)
		// Any member may approve a record; the two-person rule and the
		// re-authentication decide whether the signature is made.
		sigs.POST("", h.ApproveRecord)
	}
	sigActions := router.Group("/api/compliance/signature-actions", middleware.GlobalRateLimit())
	sigActions.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ESignature))
	{
		sigActions.GET("", h.SignatureActions)
		sigActions.PUT("/:action", admin, h.SaveSignatureAction)
	}
	policy := router.Group("/api/compliance/account-policy", middleware.GlobalRateLimit())
	policy.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ESignature), admin)
	{
		policy.GET("", h.AccountPolicy)
		policy.PUT("", h.SaveAccountPolicy)
		policy.PUT("/shared-accounts/:user_id", h.SetSharedAccount)
	}
	reviews := router.Group("/api/compliance/access-reviews", middleware.GlobalRateLimit())
	reviews.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.ESignature), admin)
	{
		reviews.GET("", h.AccessReviews)
		reviews.POST("", h.OpenAccessReview)
		reviews.GET("/:id", h.GetAccessReview)
		reviews.POST("/:id/sign", h.SignAccessReview)
	}

	hgrp := router.Group("/api/haccp", middleware.GlobalRateLimit())
	hgrp.Use(middleware.RequireAuth, middleware.OrganizationContext(), middleware.RequireModule(database, modules.HACCP))
	{
		hgrp.GET("/status", hh.Status)
		hgrp.GET("/ccps", hh.CCPs)
		hgrp.POST("/ccps", admin, hh.SaveCCP)
		hgrp.GET("/ccps/:id", hh.GetCCP)
		hgrp.PUT("/ccps/:id", admin, hh.SaveCCP)
		hgrp.DELETE("/ccps/:id", admin, hh.DeleteCCP)
		// The operators' work: manual readings, corrective actions,
		// verifications.
		hgrp.POST("/ccps/:id/readings", hh.Reading)
		hgrp.GET("/records", hh.Records)
		hgrp.GET("/gaps", hh.Gaps)
		hgrp.GET("/deviations", hh.Deviations)
		hgrp.GET("/deviations/:id", hh.GetDeviation)
		hgrp.POST("/deviations/:id/corrective-action", hh.CorrectiveAction)
		hgrp.GET("/verifications", hh.Verifications)
		hgrp.POST("/verifications", hh.AddVerification)
	}

	bg.Loop(context.Background(), "compliance", func(context.Context) { runComplianceJobs(database, ret, nightFlowNode, h.AnchorDir) })
	bg.Loop(context.Background(), "haccp", func(context.Context) { runHACCPMonitor(hs, nightFlowNode) })
}

// active reports whether this server runs the jobs (not a standby).
func active(ctx context.Context, node *cluster.Node) bool {
	if node == nil {
		return true
	}
	role, err := node.Observe(ctx)
	return err == nil && role != cluster.Standby
}

// runComplianceJobs runs, on the active server, the jobs of the
// data_integrity and esignature modules, skipping the organizations that
// switched them off: chain verification (every OPENEDGE_AUDIT_VERIFY_HOURS,
// 6 by default), the daily anchor of each chain, the retention policies
// (each once a day), the integrity proofs of the days that settled, the
// periodic access reviews.
func runComplianceJobs(db *sql.DB, ret *retention.Store, node *cluster.Node, anchorDir string) {
	j := &complianceJobs{db: db, ret: ret, anchorDir: anchorDir, lastVerify: map[int]time.Time{},
		verifyEvery: time.Duration(envInt("OPENEDGE_AUDIT_VERIFY_HOURS", 6)) * time.Hour,
		anchorEvery: time.Duration(envInt("OPENEDGE_AUDIT_ANCHOR_HOURS", 24)) * time.Hour,
		settle:      time.Duration(envInt("OPENEDGE_HISTORY_PROOF_SETTLE_HOURS", 6)) * time.Hour}
	tick := time.NewTicker(time.Duration(envInt("OPENEDGE_COMPLIANCE_TICK_SECONDS", 300)) * time.Second)
	defer tick.Stop()
	for range tick.C {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		if active(ctx, node) {
			offDI := modules.OrgsWithout(ctx, db, modules.DataIntegrity)
			j.chains(ctx, offDI)
			j.retention(ctx, offDI)
			j.proofs(ctx, offDI)
			j.reviews(ctx, modules.OrgsWithout(ctx, db, modules.ESignature))
		}
		cancel()
	}
}

// complianceJobs is the state of runComplianceJobs between ticks.
type complianceJobs struct {
	db                               *sql.DB
	ret                              *retention.Store
	anchorDir                        string
	verifyEvery, anchorEvery, settle time.Duration
	lastVerify                       map[int]time.Time
}

// chains verifies each chain when due, and anchors its head once a day.
func (j *complianceJobs) chains(ctx context.Context, off map[int]bool) {
	orgs, err := chain.Chains(ctx, j.db)
	if err != nil {
		log.Printf("[COMPLIANCE] chains: %v", err)
		return
	}
	for _, org := range orgs {
		if off[org] {
			continue
		}
		if time.Since(j.lastVerify[org]) >= j.verifyEvery {
			j.lastVerify[org] = time.Now()
			j.verify(ctx, org)
		}
		var last sql.NullTime
		_ = j.db.QueryRowContext(ctx, `SELECT max(anchored_at) FROM audit_anchors WHERE chain_org = $1`, org).Scan(&last)
		if !last.Valid || time.Since(last.Time) >= j.anchorEvery {
			if _, aerr := chain.MakeAnchor(ctx, j.db, org, j.anchorDir); aerr != nil {
				log.Printf("[COMPLIANCE] anchoring the audit chain of org %d: %v", org, aerr)
			}
		}
	}
}

// verify checks one chain; a broken one is a critical security event.
func (j *complianceJobs) verify(ctx context.Context, org int) {
	res, err := chain.VerifyOrg(ctx, j.db, org, "job")
	if err != nil {
		log.Printf("[COMPLIANCE] verifying the audit chain of org %d: %v", org, err)
		return
	}
	if res.OK {
		return
	}
	log.Printf("[COMPLIANCE] AUDIT CHAIN BROKEN, org %d: %+v", org, res.Broken)
	detail, _ := json.Marshal(res.Broken)
	var orgArg interface{}
	if org > 0 {
		orgArg = org
	}
	_, _ = j.db.ExecContext(ctx, `INSERT INTO security_events (org_id, event_type, severity, actor, resource, detail)
		VALUES ($1, 'audit_chain_broken', 'critical', 'system', 'audit_logs', $2)`, orgArg, detail)
}

// retention runs each enabled policy once a day.
func (j *complianceJobs) retention(ctx context.Context, off map[int]bool) {
	policies, err := j.ret.Policies(ctx, 0)
	if err != nil {
		log.Printf("[COMPLIANCE] retention policies: %v", err)
		return
	}
	for i := range policies {
		p := &policies[i]
		if !p.Enabled || off[p.OrgID] || (p.LastRunAt != nil && time.Since(*p.LastRunAt) < 24*time.Hour) {
			continue
		}
		res, rerr := j.ret.Run(ctx, p)
		if rerr != nil {
			log.Printf("[COMPLIANCE] retention policy %d (%s): %v", p.ID, p.Name, rerr)
			continue
		}
		details, _ := json.Marshal(map[string]interface{}{"org_id": p.OrgID, "policy_id": p.ID, "data_class": p.DataClass,
			"archived": res.Archived, "deleted": res.Deleted, "archive_id": res.ArchiveID, "cutoff": res.Cutoff})
		record.Write(j.db, record.Record{Org: p.OrgID, Username: "retention", Action: "retention.run", UserAgent: "openedge/retention", Details: details, Success: true})
	}
}

// proofs proves yesterday (UTC) once it settled, for every organization.
func (j *complianceJobs) proofs(ctx context.Context, off map[int]bool) {
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1)
	if !time.Now().UTC().After(day.AddDate(0, 0, 1).Add(j.settle)) {
		return
	}
	rows, err := j.db.QueryContext(ctx, `SELECT id FROM organizations ORDER BY id`)
	if err != nil {
		return
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil && !off[id] {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	for _, org := range ids {
		groups, gerr := j.ret.ProofGroups(ctx, org)
		if gerr != nil {
			continue
		}
		for gi := range groups {
			if _, _, perr := j.ret.ComputeProof(ctx, org, &groups[gi], day); perr != nil {
				log.Printf("[COMPLIANCE] integrity proof of org %d %s: %v", org, groups[gi].Key, perr)
			}
		}
	}
}

// reviews opens the periodic access reviews that are due.
func (j *complianceJobs) reviews(ctx context.Context, off map[int]bool) {
	due, err := esign.ReviewsDue(ctx, j.db, off)
	if err != nil {
		return
	}
	for _, org := range due {
		if _, cerr := esign.CreateReview(ctx, j.db, org, 14); cerr != nil {
			log.Printf("[COMPLIANCE] access review of org %d: %v", org, cerr)
		}
	}
}

// runHACCPMonitor monitors the control points every
// OPENEDGE_HACCP_TICK_SECONDS (15 by default) on the active server,
// skipping the organizations without the haccp module.
func runHACCPMonitor(st *haccp.Store, node *cluster.Node) {
	tick := time.NewTicker(time.Duration(envInt("OPENEDGE_HACCP_TICK_SECONDS", 15)) * time.Second)
	defer tick.Stop()
	for range tick.C {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		if active(ctx, node) {
			if err := st.Tick(ctx, modules.OrgsWithout(ctx, st.DB, modules.HACCP)); err != nil {
				log.Printf("[HACCP] monitor: %v", err)
			}
		}
		cancel()
	}
}

// haccpCurrent reads a tag's current value from Redis (good quality only).
func haccpCurrent(rc *redis.Client) func(int) (float64, time.Time, bool) {
	return func(id int) (float64, time.Time, bool) {
		if rc == nil {
			return 0, time.Time{}, false
		}
		raw, err := rc.Get(fmt.Sprintf("realtime:%d", id))
		if err != nil || raw == "" {
			return 0, time.Time{}, false
		}
		var p models.TagPayload
		if json.Unmarshal([]byte(raw), &p) != nil || p.Quality != 0 {
			return 0, time.Time{}, false
		}
		switch v := p.Value.(type) {
		case float64:
			return v, time.UnixMilli(p.Timestamp), true
		case bool:
			if v {
				return 1, time.UnixMilli(p.Timestamp), true
			}
			return 0, time.UnixMilli(p.Timestamp), true
		}
		return 0, time.Time{}, false
	}
}

// raiseHACCPAlarm opens a deviation's alarm (critical, in the ISA-18.2
// workflow) and sends it where every alarm goes.
func raiseHACCPAlarm(db *sql.DB) func(ctx context.Context, c *haccp.CCP, d *haccp.Deviation, v float64) (int, error) {
	return func(ctx context.Context, c *haccp.CCP, d *haccp.Deviation, v float64) (int, error) {
		lim := ""
		if c.LimitMin != nil {
			lim += " minimo " + reports.FormatNumber(*c.LimitMin, 2, "it")
		}
		if c.LimitMax != nil {
			lim += " massimo " + reports.FormatNumber(*c.LimitMax, 2, "it")
		}
		msg := fmt.Sprintf("HACCP %s: %s fuori dai limiti critici (%s), serve un'azione correttiva",
			c.Name, strings.TrimSpace(reports.FormatNumber(v, 2, "it")+" "+c.Unit), strings.TrimSpace(lim))
		now := time.Now()
		id, err := alarms.OpenEvent(ctx, db, *c.TagID, haccpAlarmType, "critical", msg, v, now)
		if err != nil {
			log.Printf("[HACCP] alarm of %s: %v", c.Name, err)
			return 0, err
		}
		fanOutTagAlarm(ctx, db, id, *c.TagID, haccpAlarmType, "critical", "ACTIVE", msg, v, now)
		return id, nil
	}
}

func clearHACCPAlarm(db *sql.DB) func(ctx context.Context, c *haccp.CCP, id int, v float64) {
	return func(ctx context.Context, c *haccp.CCP, id int, v float64) {
		now := time.Now()
		if err := alarms.ClearEvent(ctx, db, id, now); err != nil {
			log.Printf("[HACCP] clearing the alarm of %s: %v", c.Name, err)
			return
		}
		fanOutTagAlarm(ctx, db, id, *c.TagID, haccpAlarmType, "critical", "CLEARED", "HACCP "+c.Name+": di nuovo entro i limiti critici", v, now)
	}
}
