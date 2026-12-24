package handlers

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/reports"
)

// AssessmentHandler serves the Assessment module of the Sicurezza OT pack
// (docs/modules/ASSESSMENT.md) under /api/assessments.
//
// Who may do what is decided per organization by the store: an
// administrator, or an assessor assigned to the organization, runs its
// assessments; everybody else in the organization reads them (the
// customer's users see their results). An assessor works in another
// organization than its own through AssessmentOrgContext.
type AssessmentHandler struct {
	Store   *assessment.Store
	Reports *reports.Service
}

func (h *AssessmentHandler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, assessment.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "only an administrator or an assessor assigned to this organization may do this", "code": "assessment_read_only"})
	case errors.Is(err, assessment.ErrTooLarge):
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("the file is over %d MB", assessment.MaxEvidenceBytes>>20)})
	case assessment.IsState(err):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "assessment_state"})
	default:
		storeError(c, err, assessment.ErrNotFound, assessment.IsValidation)
	}
}

func (h *AssessmentHandler) audit(c *gin.Context, action string, details map[string]interface{}) {
	audit.Log(c, h.Store.DB, audit.Entry{Action: action, Success: true, Details: details})
}

func claimsOf(c *gin.Context) jwt.MapClaims {
	v, _ := c.Get(middleware.UserKey)
	m, _ := v.(jwt.MapClaims)
	return m
}

// actor is the caller in the organization, with its right to write.
func (h *AssessmentHandler) actor(c *gin.Context, org int) (*assessment.Actor, bool) {
	m := claimsOf(c)
	a := &assessment.Actor{}
	if m != nil {
		if f, ok := m["user_id"].(float64); ok {
			a.UserID = int(f)
		}
		a.Username, _ = m["username"].(string)
		a.Role, _ = m["role"].(string)
	}
	a.Name = a.Username
	if a.UserID > 0 {
		var full string
		if h.Store.DB.QueryRowContext(c.Request.Context(), `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, a.UserID).Scan(&full) == nil && full != "" {
			a.Name = full
		}
	}
	var home *int
	if o, ok := middleware.OrgIDFromJWT(c); ok {
		home = &o
	}
	if err := h.Store.Access(c.Request.Context(), org, a, home); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return nil, false
	}
	return a, true
}

// org and actor together.
func (h *AssessmentHandler) ctx(c *gin.Context) (int, *assessment.Actor, bool) {
	org, ok := orgOf(c)
	if !ok {
		return 0, nil, false
	}
	a, ok := h.actor(c, org)
	return org, a, ok
}

func (h *AssessmentHandler) withID(c *gin.Context) (int, int64, *assessment.Actor, bool) {
	org, a, ok := h.ctx(c)
	if !ok {
		return 0, 0, nil, false
	}
	id, ok := id64(c, "id")
	return org, id, a, ok
}

// AssessmentOrgContext is the organization context of the module's
// routes: the platform's (middleware.OrganizationContext), and besides it a
// user assigned to another organization as assessor may name that one
// (X-Organization-ID). Only these routes accept it: everywhere else the
// user stays in its own organization.
func AssessmentOrgContext(st *assessment.Store) gin.HandlerFunc {
	std := middleware.OrganizationContext()
	return func(c *gin.Context) {
		if middleware.IsGlobalAdmin(c) {
			std(c)
			return
		}
		raw := c.GetHeader("X-Organization-ID")
		if raw == "" {
			raw = c.Query("organization_id")
		}
		home, hasHome := middleware.OrgIDFromJWT(c)
		if raw == "" && !hasHome {
			// An assessor with no organization of its own: the routes that
			// need none (me, dashboard) answer; the others ask for one.
			c.Next()
			return
		}
		if raw != "" {
			want, err := strconv.Atoi(raw)
			if err != nil || want <= 0 {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid organization ID format"})
				return
			}
			if !hasHome || want != home {
				uid, _ := middleware.GetUserID(c)
				if uid <= 0 || !st.IsAssigned(c.Request.Context(), want, uid) {
					c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Organization access denied - user belongs to a different organization"})
					return
				}
				// In an organization that is not its own the caller is an
				// assessor there and nothing more: an administrator of
				// another organization must not bring its role along
				// (RequireRole and Store.Access read the role claim).
				if claims, ok := c.Get(middleware.UserKey); ok {
					if m, ok := claims.(jwt.MapClaims); ok {
						scoped := make(jwt.MapClaims, len(m))
						for k, v := range m {
							scoped[k] = v
						}
						scoped["role"] = assessment.RoleAssessor
						c.Set(middleware.UserKey, scoped)
					}
				}
				c.Set(middleware.ContextKeyOrganizationID, want)
				c.Next()
				return
			}
		}
		std(c)
	}
}

// ---- me, frameworks, assignments, custom questions ----------------------

// Me GET /api/assessments/me: the caller's role in the module and the
// organizations it may work in.
func (h *AssessmentHandler) Me(c *gin.Context) {
	ctx := c.Request.Context()
	m := claimsOf(c)
	role, _ := m["role"].(string)
	uid, _ := middleware.GetUserID(c)
	out := gin.H{"role": role, "global_admin": middleware.IsGlobalAdmin(c)}
	orgs := []assessment.OrgRef{}
	if home, ok := middleware.OrgIDFromJWT(c); ok {
		var name string
		_ = h.Store.DB.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id = $1`, home).Scan(&name)
		orgs = append(orgs, assessment.OrgRef{ID: home, Name: name})
		out["home_org_id"] = home
	}
	assigned, err := h.Store.AssignedOrgs(ctx, uid)
	if err != nil {
		h.fail(c, err)
		return
	}
	for _, o := range assigned {
		if len(orgs) == 0 || orgs[0].ID != o.ID {
			orgs = append(orgs, o)
		}
	}
	out["organizations"] = orgs
	out["assigned"] = assigned
	if org, ok := middleware.GetOrganizationID(c); ok && org > 0 {
		if a, ok := h.actor(c, org); ok {
			out["org_id"] = org
			out["writer"] = a.Writer
			// Preselected for a catalog whose questions depend on it.
			if out["entity_type"], err = h.Store.EntityType(ctx, org); err != nil {
				h.fail(c, err)
				return
			}
		}
	}
	c.JSON(http.StatusOK, out)
}

// Frameworks GET /api/assessments/frameworks: the shipped catalogs, with
// the organization's own questions counted.
func (h *AssessmentHandler) Frameworks(c *gin.Context) {
	org, _ := middleware.GetOrganizationID(c)
	type item struct {
		assessment.Summary
		Custom int `json:"custom"`
	}
	out := []item{}
	for _, f := range assessment.Frameworks() {
		x := item{Summary: f.Summarize()}
		if org > 0 {
			list, err := h.Store.ListCustom(c.Request.Context(), org, f.Key, true)
			if err != nil {
				h.fail(c, err)
				return
			}
			x.Custom = len(list)
		}
		out = append(out, x)
	}
	c.JSON(http.StatusOK, out)
}

// Framework GET /api/assessments/frameworks/:key: one catalog with its
// questions (and the organization's).
func (h *AssessmentHandler) Framework(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	f, err := h.Store.FrameworkFor(c.Request.Context(), org, c.Param("key"))
	if err != nil {
		if assessment.IsValidation(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, f)
}

// ListAssignments GET /api/assessments/assignments.
func (h *AssessmentHandler) ListAssignments(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListAssignments(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Assign POST /api/assessments/assignments {user_id} (administrators): a
// global administrator assigns any user (an assessor of the consultancy);
// an organization's administrator its own users.
func (h *AssessmentHandler) Assign(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	var in struct {
		UserID int `json:"user_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.UserID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "user_id required"})
		return
	}
	if err := h.Store.Assign(c.Request.Context(), org, in.UserID, !middleware.IsGlobalAdmin(c), username(c)); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.assign", map[string]interface{}{"org_id": org, "user_id": in.UserID})
	c.JSON(http.StatusCreated, gin.H{"org_id": org, "user_id": in.UserID})
}

// Unassign DELETE /api/assessments/assignments/:user_id.
func (h *AssessmentHandler) Unassign(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	uid, ok := intParam(c, "user_id")
	if !ok {
		return
	}
	if err := h.Store.Unassign(c.Request.Context(), org, uid); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.unassign", map[string]interface{}{"org_id": org, "user_id": uid})
	c.Status(http.StatusNoContent)
}

// ListCustom GET /api/assessments/custom-questions?framework=.
func (h *AssessmentHandler) ListCustom(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.ListCustom(c.Request.Context(), org, c.Query("framework"), false)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// SaveCustom POST/PUT /api/assessments/custom-questions[/:cid]
// {framework, active, question}.
func (h *AssessmentHandler) SaveCustom(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.fail(c, assessment.ErrForbidden)
		return
	}
	var in struct {
		Framework string              `json:"framework"`
		Active    *bool               `json:"active"`
		Question  assessment.Question `json:"question"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	id := 0
	if c.Param("cid") != "" {
		var ok bool
		if id, ok = intParam(c, "cid"); !ok {
			return
		}
	}
	active := in.Active == nil || *in.Active
	x, err := h.Store.SaveCustom(c.Request.Context(), org, id, in.Framework, active, &in.Question, a.Username)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.custom_question.save", map[string]interface{}{"org_id": org, "id": x.ID, "framework": x.Framework, "qid": x.Question.ID})
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	c.JSON(status, x)
}

// DeleteCustom DELETE /api/assessments/custom-questions/:cid.
func (h *AssessmentHandler) DeleteCustom(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.fail(c, assessment.ErrForbidden)
		return
	}
	id, ok := intParam(c, "cid")
	if !ok {
		return
	}
	if err := h.Store.DeleteCustom(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Dashboard GET /api/assessments/dashboard?scope=all: assessments per
// customer, trend, open gaps and actions. scope=all: every organization the
// caller may see — all for a global administrator, its own and the
// assigned ones for an assessor; otherwise the organization in context.
func (h *AssessmentHandler) Dashboard(c *gin.Context) {
	ctx := c.Request.Context()
	var orgs []int
	org, hasOrg := middleware.GetOrganizationID(c)
	switch {
	case c.Query("scope") == "all" && middleware.IsGlobalAdmin(c):
		rows, err := h.Store.DB.QueryContext(ctx, `SELECT o.id FROM organizations o WHERE EXISTS (SELECT 1 FROM assessments a WHERE a.org_id = o.id)
			OR EXISTS (SELECT 1 FROM assessment_assignments x WHERE x.org_id = o.id) ORDER BY o.name`)
		if err != nil {
			h.fail(c, err)
			return
		}
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				orgs = append(orgs, id)
			}
		}
		_ = rows.Close()
	case c.Query("scope") == "all":
		if home, ok := middleware.OrgIDFromJWT(c); ok {
			orgs = append(orgs, home)
		}
		uid, _ := middleware.GetUserID(c)
		assigned, err := h.Store.AssignedOrgs(ctx, uid)
		if err != nil {
			h.fail(c, err)
			return
		}
		for _, o := range assigned {
			if len(orgs) == 0 || orgs[0] != o.ID {
				orgs = append(orgs, o.ID)
			}
		}
	case hasOrg && org > 0:
		orgs = []int{org}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "select an organization first"})
		return
	}
	out, err := h.Store.Dashboard(ctx, orgs)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// VerifyChain GET /api/assessments/snapshots/verify: the organization's
// frozen assessments, their hash chain and the audit trail's records of it.
func (h *AssessmentHandler) VerifyChain(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	st, err := h.Store.VerifySnapshots(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, st)
}

// ---- assessments ----------------------------------------------------------

// List GET /api/assessments?status=&q=.
func (h *AssessmentHandler) List(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	list, err := h.Store.List(c.Request.Context(), org, assessment.ListFilter{Status: c.Query("status"), Q: c.Query("q")}, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// Create POST /api/assessments.
func (h *AssessmentHandler) Create(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in assessment.CreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	x, err := h.Store.Create(c.Request.Context(), org, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.create", map[string]interface{}{"org_id": org, "assessment_id": x.ID, "number": x.Number, "frameworks": in.Frameworks, "entity_type": in.EntityType})
	c.JSON(http.StatusCreated, x)
}

// Get GET /api/assessments/:id.
func (h *AssessmentHandler) Get(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	x, err := h.Store.Get(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, x)
}

// Update PUT /api/assessments/:id.
func (h *AssessmentHandler) Update(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in assessment.UpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	x, err := h.Store.Update(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, x)
}

// Delete DELETE /api/assessments/:id (administrators, not frozen).
func (h *AssessmentHandler) Delete(c *gin.Context) {
	org, id, _, ok := h.withID(c)
	if !ok {
		return
	}
	if err := h.Store.Delete(c.Request.Context(), org, id); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.delete", map[string]interface{}{"org_id": org, "assessment_id": id})
	c.Status(http.StatusNoContent)
}

// Interview GET /api/assessments/:id/interview: everything the interview
// needs in one call — the assessment, its frameworks with their questions,
// zones, answers and figures (the tablet keeps it for offline use).
func (h *AssessmentHandler) Interview(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	x, err := h.Store.Get(ctx, org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	fws, zones, answers, err := h.Store.Load(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	list := make([]*assessment.Answer, 0, len(answers))
	for _, v := range answers {
		list = append(list, v)
	}
	c.JSON(http.StatusOK, gin.H{"assessment": x, "frameworks": fws, "zones": zones, "answers": list, "score": assessment.Score(fws, zones, answers),
		"evidence_modules": h.Store.EvidenceModules(ctx, org, fws)})
}

// SaveAnswers PUT /api/assessments/:id/answers {answers: […]}: one or more
// answers (the interview's autosave, the offline queue, an import, the
// CLI and MCP's bulk answers).
func (h *AssessmentHandler) SaveAnswers(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in struct {
		Answers []assessment.AnswerInput `json:"answers"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := h.Store.SaveAnswers(c.Request.Context(), org, id, in.Answers, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(res.Saved) > 0 {
		h.audit(c, "assessment.answer", map[string]interface{}{"org_id": org, "assessment_id": id, "answers": len(res.Saved),
			"conflicts": len(res.Conflicts)})
	}
	c.JSON(http.StatusOK, res)
}

// Score GET /api/assessments/:id/score.
func (h *AssessmentHandler) Score(c *gin.Context) {
	org, id, _, ok := h.withID(c)
	if !ok {
		return
	}
	r, err := h.Store.Score(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, r)
}

// Gaps GET /api/assessments/:id/gaps: the gaps by risk with the action of
// each, and the roadmap.
func (h *AssessmentHandler) Gaps(c *gin.Context) {
	org, id, _, ok := h.withID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	r, err := h.Store.Score(ctx, org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	acts, err := h.Store.ListActions(ctx, org, assessment.ActionFilter{AssessmentID: id})
	if err != nil {
		h.fail(c, err)
		return
	}
	type gap struct {
		assessment.Gap
		Key    string             `json:"key"`
		Action *assessment.Action `json:"action,omitempty"`
	}
	byKey := map[string]*assessment.Action{}
	for i := range acts {
		if acts[i].Status != assessment.ActionCancelled {
			byKey[acts[i].Framework+"|"+acts[i].QuestionID+"|"+acts[i].ZoneName] = &acts[i]
		}
	}
	out := make([]gap, 0, len(r.Gaps))
	for gi := range r.Gaps {
		g := &r.Gaps[gi]
		out = append(out, gap{Gap: *g, Key: assessment.AnswerKey(g.Framework, g.QuestionID, g.ZoneID), Action: byKey[g.Framework+"|"+g.QuestionID+"|"+g.Zone]})
	}
	c.JSON(http.StatusOK, gin.H{"gaps": out, "roadmap": r.Roadmap, "effort_days": r.EffortDays})
}

// ActionsFromGaps POST /api/assessments/:id/actions {keys, owner_id,
// min_risk}: one remediation action per gap.
func (h *AssessmentHandler) ActionsFromGaps(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in assessment.GapActionsInput
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	list, err := h.Store.ActionsFromGaps(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.actions.create", map[string]interface{}{"org_id": org, "assessment_id": id, "actions": len(list)})
	c.JSON(http.StatusCreated, list)
}

// ListComments GET /api/assessments/:id/comments?framework=&question_id=&zone_id=.
func (h *AssessmentHandler) ListComments(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if _, err := h.Store.Get(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	zone, _ := strconv.ParseInt(c.Query("zone_id"), 10, 64)
	list, err := h.Store.Comments(c.Request.Context(), org, id, c.Query("framework"), c.Query("question_id"), zone)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddComment POST /api/assessments/:id/comments {framework, question_id, zone_id, body}.
func (h *AssessmentHandler) AddComment(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in assessment.Comment
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	x, err := h.Store.AddComment(c.Request.Context(), org, id, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, x)
}

// ListEvidence GET /api/assessments/:id/evidence.
func (h *AssessmentHandler) ListEvidence(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if _, err := h.Store.Get(c.Request.Context(), org, id, a); err != nil {
		h.fail(c, err)
		return
	}
	list, err := h.Store.ListEvidence(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// AddEvidence POST /api/assessments/:id/evidence (multipart: file,
// framework, question_id, zone_id, note, client_id).
func (h *AssessmentHandler) AddEvidence(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, assessment.MaxEvidenceBytes+(1<<20))
	fh, err := c.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			h.fail(c, assessment.ErrTooLarge)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "a file is required (multipart field \"file\")"})
		return
	}
	if fh.Size > assessment.MaxEvidenceBytes {
		h.fail(c, assessment.ErrTooLarge)
		return
	}
	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the file could not be read"})
		return
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, assessment.MaxEvidenceBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "the file could not be read"})
		return
	}
	zone, _ := strconv.ParseInt(c.PostForm("zone_id"), 10, 64)
	e := &assessment.Evidence{Framework: c.PostForm("framework"), QuestionID: c.PostForm("question_id"), ZoneID: zone, Filename: fh.Filename,
		Note: c.PostForm("note"), ClientID: c.PostForm("client_id")}
	x, err := h.Store.AddEvidence(c.Request.Context(), org, id, e, data, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.evidence.add", map[string]interface{}{"org_id": org, "assessment_id": id, "evidence_id": x.ID, "sha256": x.SHA256,
		"size": x.Size, "question_id": x.QuestionID})
	c.JSON(http.StatusCreated, x)
}

// GetEvidence GET /api/assessments/:id/evidence/:eid: the file. Served as
// an attachment (images inline), never sniffed by the browser.
func (h *AssessmentHandler) GetEvidence(c *gin.Context) {
	org, id, _, ok := h.withID(c)
	if !ok {
		return
	}
	eid, ok := id64(c, "eid")
	if !ok {
		return
	}
	e, data, err := h.Store.GetEvidence(c.Request.Context(), org, id, eid)
	if err != nil {
		h.fail(c, err)
		return
	}
	disp := "attachment"
	if strings.HasPrefix(e.ContentType, "image/") && c.Query("download") == "" {
		disp = "inline"
	}
	c.Header("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, e.Filename))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	c.Header("Cache-Control", "private, max-age=300")
	c.Data(http.StatusOK, e.ContentType, data)
}

// DeleteEvidence DELETE /api/assessments/:id/evidence/:eid.
func (h *AssessmentHandler) DeleteEvidence(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	eid, ok := id64(c, "eid")
	if !ok {
		return
	}
	if err := h.Store.DeleteEvidence(c.Request.Context(), org, id, eid, a); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.evidence.delete", map[string]interface{}{"org_id": org, "assessment_id": id, "evidence_id": eid})
	c.Status(http.StatusNoContent)
}

// Transition POST /api/assessments/:id/{submit,reopen,reassess}.
func (h *AssessmentHandler) Transition(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, id, a, ok := h.withID(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		var x *assessment.Assessment
		var err error
		switch action {
		case "submit":
			x, err = h.Store.Submit(ctx, org, id, a)
		case "reopen":
			x, err = h.Store.Reopen(ctx, org, id, a)
		case "reassess":
			x, err = h.Store.Reassess(ctx, org, id, a)
		}
		if err != nil {
			h.fail(c, err)
			return
		}
		h.audit(c, "assessment."+action, map[string]interface{}{"org_id": org, "assessment_id": id, "result_id": x.ID})
		status := http.StatusOK
		if action == "reassess" {
			status = http.StatusCreated
		}
		c.JSON(status, x)
	}
}

// Freeze POST /api/assessments/:id/freeze {note, signature?}: the
// sign-off. With the Compliance pack's esignature module on, an electronic
// signature (assessment.approve, required by default; 428 until the
// request carries one); otherwise a simple approval by the caller. Only a
// person signs off: the MCP server, API keys and delegated tokens are
// refused whatever the settings.
func (h *AssessmentHandler) Freeze(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	if !a.Writer {
		h.fail(c, assessment.ErrForbidden)
		return
	}
	if !esign.Interactive(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "an assessment is signed off by a person in their own session, not by an agent or an API key",
			"code": esign.CodeNotInteractive})
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&in)
	ctx := c.Request.Context()
	cur, err := h.Store.Get(ctx, org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if cur.Status != assessment.StatusReview {
		h.fail(c, &assessment.StateError{Msg: "only an assessment under review is signed off and frozen (submit it first)"})
		return
	}
	rid := strconv.FormatInt(id, 10)
	content, author, err := esign.Record(ctx, h.Store.DB, org, assessment.RecordType, rid)
	if err != nil {
		h.fail(c, err)
		return
	}
	ap := assessment.Approval{Kind: "approval", By: a.Username, Name: a.Name, Note: strings.TrimSpace(in.Note)}
	sig, ok := signatureGate(c, org, &esign.Target{Action: assessment.ActionApprove, RecordType: assessment.RecordType, RecordID: rid,
		Content: content, AuthorID: author})
	if !ok {
		return
	}
	if sig != nil {
		ap.Kind, ap.SignatureID, ap.Name, ap.Meaning = "signature", &sig.ID, sig.PrintedName, sig.Meaning
		if sig.Reason != "" && ap.Note == "" {
			ap.Note = sig.Reason
		}
	}
	x, err := h.Store.Freeze(ctx, org, id, &assessment.FreezeInfo{Approval: ap, IP: c.ClientIP(), UserAgent: c.Request.UserAgent()}, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Set("audit.logged", true) // the freeze wrote its own record, in its transaction
	c.JSON(http.StatusOK, x)
}

// Delta GET /api/assessments/:id/delta: what changed since the assessment
// it re-assesses.
func (h *AssessmentHandler) Delta(c *gin.Context) {
	org, id, _, ok := h.withID(c)
	if !ok {
		return
	}
	d, err := h.Store.DeltaOf(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

// Snapshot GET /api/assessments/:id/snapshot: the frozen content, its hash
// and whether it still gives it.
func (h *AssessmentHandler) Snapshot(c *gin.Context) {
	org, id, _, ok := h.withID(c)
	if !ok {
		return
	}
	s, err := h.Store.GetSnapshot(c.Request.Context(), org, id)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

func langOf(c *gin.Context, def string) string {
	switch c.Query("lang") {
	case "en":
		return "en"
	case "it":
		return "it"
	}
	return def
}

// generate renders an assessment's report through the report registry
// (templates assessment-executive and assessment-technical), with the
// organization's name and logo.
func (h *AssessmentHandler) generate(c *gin.Context, org int, x *assessment.Assessment, kind, lang string, formats []string) (*reports.Generated, string, error) {
	ctx := c.Request.Context()
	key := assessment.TemplateTechnical
	if kind == "executive" {
		key = assessment.TemplateExecutive
	}
	def, _ := assessment.TemplateFor(key, x, lang)
	if key == assessment.TemplateExecutive {
		def.Title = map[string]string{"it": "Assessment di sicurezza OT — sintesi per la direzione", "en": "OT security assessment — executive summary"}[lang]
	} else {
		def.Title = map[string]string{"it": "Assessment di sicurezza OT — rapporto tecnico", "en": "OT security assessment — technical report"}[lang]
	}
	def.Header.Subtitle = x.Number + " · " + x.Title
	svc := h.svc()
	loc, err := svc.Zone(ctx, org, "", def)
	if err != nil {
		loc = time.UTC
	}
	to := time.Now()
	from := x.StartedAt
	if x.FrozenAt != nil {
		to = *x.FrozenAt
	}
	if !from.Before(to) {
		from = to.Add(-time.Hour)
	}
	g, err := svc.Generate(ctx, org, def, reports.PeriodCustom, from, to, loc, formats)
	if err != nil {
		return nil, key, err
	}
	files := map[string]string{}
	for f, data := range g.Files {
		files[f] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	h.audit(c, "report.generate", map[string]interface{}{"org_id": org, "template": key, "assessment_id": x.ID, "language": lang, "files_sha256": files})
	return g, key, nil
}

func (h *AssessmentHandler) svc() *reports.Service {
	if h.Reports != nil {
		return h.Reports
	}
	return &reports.Service{DB: h.Store.DB, Store: &reports.Store{DB: h.Store.DB}}
}

func reportName(x *assessment.Assessment, key, lang, format string) string {
	kind := map[string]string{assessment.TemplateExecutive: "sintesi", assessment.TemplateTechnical: "tecnico"}[key]
	if lang == "en" {
		kind = map[string]string{assessment.TemplateExecutive: "executive", assessment.TemplateTechnical: "technical"}[key]
	}
	return strings.ToLower(x.Number) + "-" + kind + "." + format
}

// Report GET /api/assessments/:id/report.pdf?kind=executive|technical&lang=it|en&format=pdf|xlsx:
// the report as a file.
func (h *AssessmentHandler) Report(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	x, err := h.Store.Get(c.Request.Context(), org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	lang := langOf(c, x.Language)
	format := c.DefaultQuery("format", "pdf")
	if format != "pdf" && format != "xlsx" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "format: pdf or xlsx"})
		return
	}
	g, key, err := h.generate(c, org, x, c.Query("kind"), lang, []string{format})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	sendReportFile(c, reportName(x, key, lang, format), format, g.Files[format])
}

// ArchiveReport POST /api/assessments/:id/report {kind, lang, formats}: the
// report generated into the report archive (Report › Archivio), with a
// signed download link when links are configured — what the CLI and the
// MCP server hand to a person.
func (h *AssessmentHandler) ArchiveReport(c *gin.Context) {
	org, id, a, ok := h.withID(c)
	if !ok {
		return
	}
	var in struct {
		Kind    string   `json:"kind"`
		Lang    string   `json:"lang"`
		Formats []string `json:"formats"`
	}
	_ = c.ShouldBindJSON(&in)
	ctx := c.Request.Context()
	x, err := h.Store.Get(ctx, org, id, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	if !a.Writer {
		// Readers download the report (GET …/report.pdf); writing to the
		// archive is the assessors'.
		h.fail(c, assessment.ErrForbidden)
		return
	}
	lang := in.Lang
	if lang != "it" && lang != "en" {
		lang = x.Language
	}
	if len(in.Formats) == 0 {
		in.Formats = []string{"pdf"}
	}
	for _, f := range in.Formats {
		if f != "pdf" && f != "xlsx" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "formats: pdf, xlsx"})
			return
		}
	}
	g, key, err := h.generate(c, org, x, in.Kind, lang, in.Formats)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "the report could not be generated"})
		return
	}
	svc := h.svc()
	aid, err := svc.ArchiveRecord(ctx, org, g.Doc.Title+" · "+x.Number, g.Doc.From, g.Doc.To, g, a.Username)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := gin.H{"archive_id": aid, "template": key, "language": lang, "files": map[string]int{}}
	links := map[string]string{}
	for f, data := range g.Files {
		out["files"].(map[string]int)[f] = len(data)
		if path, _, err := svc.Link(ctx, org, aid, f, 24*time.Hour); err == nil {
			links[f] = path
		}
	}
	out["links"] = links
	out["download"] = fmt.Sprintf("/api/reports/archive/%d/files/{format}", aid)
	c.JSON(http.StatusCreated, out)
}

// Export GET /api/assessments/:id/export.{csv,xlsx,json}?what=answers|gaps&lang=.
func (h *AssessmentHandler) Export(format string) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, id, _, ok := h.withID(c)
		if !ok {
			return
		}
		x, err := h.Store.BuildExport(c.Request.Context(), org, id, c.Query("lang"))
		if err != nil {
			h.fail(c, err)
			return
		}
		var data []byte
		name := strings.ToLower(x.Assessment.Number)
		ctype := ""
		switch format {
		case "csv":
			if c.Query("what") == "gaps" {
				data, name = assessment.GapsCSV(x), name+"-gaps.csv"
			} else {
				data, name = assessment.AnswersCSV(x), name+"-answers.csv"
			}
			ctype = "text/csv; charset=utf-8"
		case "xlsx":
			data, err = assessment.XLSX(x)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "the workbook could not be generated"})
				return
			}
			name += ".xlsx"
			ctype = reports.ContentTypes["xlsx"]
		default:
			data, _ = json.MarshalIndent(x, "", "  ")
			name += ".json"
			ctype = "application/json"
		}
		h.audit(c, "assessment.export", map[string]interface{}{"org_id": org, "assessment_id": id, "format": format, "what": c.Query("what"),
			"sha256": fmt.Sprintf("%x", sha256.Sum256(data))})
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
		c.Header("Cache-Control", "no-store")
		c.Data(http.StatusOK, ctype, data)
	}
}

// ---- remediation actions -------------------------------------------------

// ListActions GET /api/assessments/actions?assessment_id=&status=&mine=&overdue=.
func (h *AssessmentHandler) ListActions(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	f := assessment.ActionFilter{Status: c.Query("status"), Overdue: c.Query("overdue") == "1" || c.Query("overdue") == "true"}
	f.AssessmentID, _ = strconv.ParseInt(c.Query("assessment_id"), 10, 64)
	if c.Query("mine") == "1" || c.Query("mine") == "true" {
		f.OwnerID = a.UserID
	}
	list, err := h.Store.ListActions(c.Request.Context(), org, f)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

// CreateAction POST /api/assessments/actions (by hand).
func (h *AssessmentHandler) CreateAction(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	var in assessment.ActionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	x, err := h.Store.CreateAction(c.Request.Context(), org, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, x)
}

// UpdateAction PUT /api/assessments/actions/:aid.
func (h *AssessmentHandler) UpdateAction(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	aid, ok := id64(c, "aid")
	if !ok {
		return
	}
	var in assessment.ActionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	x, err := h.Store.UpdateAction(c.Request.Context(), org, aid, &in, a)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(c, "assessment.action.update", map[string]interface{}{"org_id": org, "action_id": aid, "status": x.Status})
	c.JSON(http.StatusOK, x)
}

// DeleteAction DELETE /api/assessments/actions/:aid.
func (h *AssessmentHandler) DeleteAction(c *gin.Context) {
	org, a, ok := h.ctx(c)
	if !ok {
		return
	}
	aid, ok := id64(c, "aid")
	if !ok {
		return
	}
	if err := h.Store.DeleteAction(c.Request.Context(), org, aid, a); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// People GET /api/assessments/people: who an action can be given to.
func (h *AssessmentHandler) People(c *gin.Context) {
	org, ok := orgOf(c)
	if !ok {
		return
	}
	list, err := h.Store.People(c.Request.Context(), org)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}
