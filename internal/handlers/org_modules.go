package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lib/pq"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// Which modules an organization uses (internal/modules, docs/reference/MODULES.md).
//
// GET answers every module of the catalog with its effective state: core
// modules always on, a vertical one on unless switched off (no row =
// enabled). Everyone in the organization may read it — the menu needs it.
//
// PUT changes the vertical modules. Only a global administrator may: the
// packs are what the platform operator offers each organization. Switching
// off keeps the module's data; switching back on shows it again.

// moduleState is one module in the GET/PUT answer.
type moduleState struct {
	Key     string `json:"key"`
	Pack    string `json:"pack"`
	Core    bool   `json:"core"`
	Enabled bool   `json:"enabled"`
}

func moduleStates(disabled []string) []moduleState {
	off := map[string]bool{}
	for _, k := range disabled {
		off[k] = true
	}
	out := make([]moduleState, 0, len(modules.Catalog))
	for i := range modules.Catalog {
		m := &modules.Catalog[i]
		out = append(out, moduleState{Key: m.Key, Pack: m.Pack, Core: m.Core, Enabled: m.Core || !off[m.Key]})
	}
	return out
}

// GetModuleCatalog handles GET /api/modules/catalog: the packs and modules
// the platform is made of, for the menu filter and the Modules page.
func GetModuleCatalog(c *gin.Context) {
	list := make([]modules.Module, len(modules.Catalog))
	for i := range modules.Catalog {
		m := modules.Catalog[i]
		// Lists, never null, so the UI iterates them without checks.
		m.Requires = nonNil(m.Requires)
		m.NavPaths = nonNil(m.NavPaths)
		m.APIPrefixes = nonNil(m.APIPrefixes)
		list[i] = m
	}
	c.JSON(http.StatusOK, gin.H{"packs": modules.Packs, "modules": list})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// GetModules handles GET /api/organizations/:id/modules.
func (h *OrganizationsHandler) GetModules(c *gin.Context) {
	id, ok := orgLogoTarget(c)
	if !ok {
		return
	}
	disabled, err := modules.Disabled(c.Request.Context(), h.db, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read modules"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"modules": moduleStates(disabled), "disabled": disabled})
}

// moduleChange is the PUT body. Three ways to say it, combinable:
//
//	{"disabled": ["oee", "recipes"]}   the whole set of modules off
//	{"enable":  ["oee"]}               switch on, with what it requires
//	{"disable": ["shifts"]}            switch off, with what requires it
//
// Without "disabled" the change applies to the current set. The result is
// always consistent with the dependencies (modules.Resolve).
type moduleChange struct {
	Disabled *[]string `json:"disabled"`
	Enable   []string  `json:"enable"`
	Disable  []string  `json:"disable"`
}

// validateModuleChange refuses a key that is not a vertical module: a typo
// must not be written, and the core cannot be switched off.
func validateModuleChange(req *moduleChange) (string, bool) {
	var all []string
	if req.Disabled != nil {
		all = append(all, *req.Disabled...)
	}
	all = append(all, req.Enable...)
	all = append(all, req.Disable...)
	for _, k := range all {
		if modules.IsCore(k) {
			return "module " + k + " is part of the core and is always on", false
		}
		if !modules.Valid(k) {
			return "unknown module: " + k, false
		}
	}
	return "", true
}

// SetModules handles PUT /api/organizations/:id/modules (global admin).
func (h *OrganizationsHandler) SetModules(c *gin.Context) {
	if !middleware.IsGlobalAdmin(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only a global administrator changes an organization's modules"})
		return
	}
	id, ok := orgLogoTarget(c)
	if !ok {
		return
	}
	var req moduleChange
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": `body must be {"disabled": [...]} and/or {"enable": [...], "disable": [...]}`})
		return
	}
	if msg, ok := validateModuleChange(&req); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	ctx := c.Request.Context()
	var exists bool
	if err := h.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM organizations WHERE id = $1)`, id).Scan(&exists); err != nil || !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "organization not found"})
		return
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save modules"})
		return
	}
	defer func() { _ = tx.Rollback() }()

	var base []string
	if req.Disabled != nil {
		base = *req.Disabled
	} else {
		cur, err := modules.Disabled(ctx, tx, id)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read modules"})
			return
		}
		base = cur
	}
	disabled := modules.Resolve(base, req.Enable, req.Disable)

	// Rows for vertical modules only: rows a former version stored for keys
	// that are now core are left alone and ignored, as everywhere else.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM organization_modules WHERE org_id = $1 AND module_key = ANY($2)`,
		id, pq.Array(modules.Vertical())); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save modules"})
		return
	}
	for _, k := range disabled {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO organization_modules (org_id, module_key, enabled) VALUES ($1, $2, false)`,
			id, k); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save modules"})
			return
		}
	}
	if err := tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save modules"})
		return
	}
	audit.Log(c, h.db, audit.Entry{Action: "organization.modules", Success: true,
		Details: map[string]interface{}{"org_id": id, "disabled": disabled}})
	c.JSON(http.StatusOK, gin.H{"modules": moduleStates(disabled), "disabled": disabled})
}
