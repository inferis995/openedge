package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/gs1"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
)

// GS1 identification (docs/modules/GS1.md): the organization's settings, the
// labels of articles and lots (a GS1 Digital Link QR code and a GS1-128
// barcode) and the reading of a scanned GS1 code.

// GS1Handler serves /api/gs1 and the labels of articles and lots.
type GS1Handler struct {
	DB    *sql.DB
	Store *mes.Store
}

// GS1Settings are an organization's GS1 settings.
type GS1Settings struct {
	// CompanyPrefix is the GS1 Company Prefix the organization licensed
	// (4 to 12 digits): an article's GTIN that does not begin with it is
	// flagged, not refused (a reseller labels others' products).
	CompanyPrefix string `json:"company_prefix"`
	// ResolverURL is where the Digital Link QR codes point: the company's
	// own resolver, or GS1's (gs1.DefaultResolver) when empty.
	ResolverURL string     `json:"resolver_url"`
	UpdatedBy   string     `json:"updated_by,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

func (h *GS1Handler) settings(c *gin.Context, org int) (GS1Settings, error) {
	var s GS1Settings
	var at time.Time
	err := h.DB.QueryRowContext(c.Request.Context(), `SELECT company_prefix, resolver_url, updated_by, updated_at
		FROM gs1_settings WHERE org_id = $1`, org).Scan(&s.CompanyPrefix, &s.ResolverURL, &s.UpdatedBy, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err == nil {
		s.UpdatedAt = &at
	}
	return s, err
}

// GetSettings GET /api/gs1/settings.
func (h *GS1Handler) GetSettings(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	s, err := h.settings(c, org)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"settings": s, "default_resolver": gs1.DefaultResolver})
}

// checkResolver: an https URL without query or fragment (the Digital
// Link path is appended to it).
func checkResolver(s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || len(s) > 200 {
		return "", errors.New("resolver_url: an https address without query, like https://id.example.com")
	}
	return s, nil
}

// SaveSettings PUT /api/gs1/settings (administrators).
func (h *GS1Handler) SaveSettings(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in GS1Settings
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	in.CompanyPrefix = strings.TrimSpace(in.CompanyPrefix)
	if in.CompanyPrefix != "" {
		if err := gs1.ValidCompanyPrefix(in.CompanyPrefix); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	r, err := checkResolver(in.ResolverURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	in.ResolverURL = r
	if _, err := h.DB.ExecContext(c.Request.Context(), `INSERT INTO gs1_settings (org_id, company_prefix, resolver_url, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (org_id) DO UPDATE SET company_prefix = EXCLUDED.company_prefix, resolver_url = EXCLUDED.resolver_url,
			updated_by = EXCLUDED.updated_by, updated_at = NOW()`, org, in.CompanyPrefix, in.ResolverURL, mesUser(c)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	audit.Log(c, h.DB, audit.Entry{Action: "gs1.settings", Success: true, Details: map[string]interface{}{
		"company_prefix": in.CompanyPrefix, "resolver_url": in.ResolverURL}})
	h.GetSettings(c)
}

// Label is what a GS1 label carries, ready to print.
type Label struct {
	Elements []gs1.Element `json:"elements"`
	// HRI is the text printed under the barcode: (01)…(17)…(10)….
	HRI string `json:"hri"`
	// DigitalLink is the URI the QR code carries.
	DigitalLink string `json:"digital_link"`
	QR          string `json:"qr_png"`
	// GS1128 is the linear barcode, "" with GS1128Error when the data
	// does not fit one.
	GS1128      string        `json:"gs1_128_png,omitempty"`
	GS1128Error string        `json:"gs1_128_error,omitempty"`
	Article     *LabelArticle `json:"article,omitempty"`
	Lot         *mes.Lot      `json:"lot,omitempty"`
	// Warnings say what is not wrong but worth knowing (a GTIN outside
	// the company prefix).
	Warnings []string `json:"warnings,omitempty"`

	qrPNG, gs1128PNG []byte
}

// LabelArticle is the article a label names.
type LabelArticle struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
	UOM  string `json:"uom"`
	GTIN string `json:"gtin"`
}

// labelError is a label that cannot be made from the record's data (422).
type labelError struct{ msg string }

func (e *labelError) Error() string { return e.msg }

// makeLabel draws the label of the elements.
func (h *GS1Handler) makeLabel(c *gin.Context, org int, els []gs1.Element) (*Label, error) {
	if err := gs1.Check(els); err != nil {
		return nil, &labelError{err.Error()}
	}
	set, err := h.settings(c, org)
	if err != nil {
		return nil, err
	}
	dl, err := gs1.DigitalLink(set.ResolverURL, els)
	if err != nil {
		return nil, &labelError{err.Error()}
	}
	l := &Label{Elements: els, HRI: gs1.HRI(els), DigitalLink: dl}
	png, err := gs1.QRPNG(dl, 360)
	if err != nil {
		return nil, &labelError{err.Error()}
	}
	l.QR, l.qrPNG = gs1.DataURL(png), png
	if png, err = gs1.GS1128PNG(els, 900, 150); err != nil {
		l.GS1128Error = err.Error()
	} else {
		l.GS1128, l.gs1128PNG = gs1.DataURL(png), png
	}
	// GTIN-12, -13 and -14 carry the company prefix after the indicator
	// digit; a GTIN-8 has none.
	if g := els[0].Value; set.CompanyPrefix != "" && els[0].AI == "01" && !strings.HasPrefix(g, "000000") &&
		!strings.HasPrefix(g[1:], set.CompanyPrefix) {
		l.Warnings = append(l.Warnings, "the GTIN does not begin with the company prefix "+set.CompanyPrefix)
	}
	return l, nil
}

// answerLabel answers a label as JSON, or one barcode as a PNG with
// ?format=qr or ?format=gs1-128.
func answerLabel(c *gin.Context, l *Label, err error, name string) {
	var le *labelError
	switch {
	case errors.As(err, &le):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": le.msg})
		return
	case err != nil:
		mesError(c, err)
		return
	}
	var png []byte
	switch c.Query("format") {
	case "", "json":
		c.JSON(http.StatusOK, l)
		return
	case "qr":
		png = l.qrPNG
	case "gs1-128":
		if l.gs1128PNG == nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": l.GS1128Error})
			return
		}
		png = l.gs1128PNG
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "format: json, qr or gs1-128"})
		return
	}
	c.Header("Content-Disposition", `inline; filename="`+name+"-"+c.Query("format")+`.png"`)
	c.Data(http.StatusOK, "image/png", png)
}

func (h *GS1Handler) article(c *gin.Context, org int, where string, arg interface{}) (*LabelArticle, error) {
	var a LabelArticle
	err := h.DB.QueryRowContext(c.Request.Context(), `SELECT id, code, name, uom, gtin FROM articles WHERE org_id = $1 AND `+where,
		org, arg).Scan(&a.ID, &a.Code, &a.Name, &a.UOM, &a.GTIN)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &a, err
}

// ArticleLabel GET /api/articles/:id/gs1: the GTIN alone.
func (h *GS1Handler) ArticleLabel(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	a, err := h.article(c, org, "id = $2", id)
	if err == nil && a == nil {
		err = mes.ErrNotFound
	}
	if err == nil && a.GTIN == "" {
		err = &labelError{"the article has no GTIN"}
	}
	var l *Label
	if err == nil {
		if l, err = h.makeLabel(c, org, []gs1.Element{{AI: "01", Value: a.GTIN}}); err == nil {
			l.Article = a
		}
	}
	name := "article"
	if a != nil {
		name = a.Code
	}
	answerLabel(c, l, err, safeName(name))
}

// LotElements are the GS1 elements of a lot of an article: GTIN (01),
// production date (11), expiry date (17) and the lot code (10).
func LotElements(gtin string, l *mes.Lot) ([]gs1.Element, error) {
	els := []gs1.Element{{AI: "01", Value: gtin}}
	for _, d := range []struct {
		ai string
		v  *string
	}{{"11", l.ProductionDate}, {"17", l.ExpiryDate}} {
		if d.v == nil || *d.v == "" {
			continue
		}
		t, err := time.Parse("2006-01-02", *d.v)
		if err != nil {
			return nil, err
		}
		els = append(els, gs1.Element{AI: d.ai, Value: gs1.FormatDate(t)})
	}
	return append(els, gs1.Element{AI: "10", Value: l.Code}), nil
}

// LotLabel GET /api/traceability/lots/:id/gs1: the GTIN of the lot's
// article (the article whose code is the lot's item), the dates and the
// lot code.
func (h *GS1Handler) LotLabel(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	lot, err := h.Store.GetLot(c.Request.Context(), org, id)
	if err != nil {
		mesError(c, err)
		return
	}
	var a *LabelArticle
	if lot.Item != "" {
		if a, err = h.article(c, org, "code = $2", lot.Item); err != nil {
			mesError(c, err)
			return
		}
	}
	var l *Label
	switch {
	case a == nil:
		err = &labelError{"the lot's item is not an article of the item master: a GS1 label needs the article's GTIN"}
	case a.GTIN == "":
		err = &labelError{"article " + a.Code + " has no GTIN"}
	default:
		var els []gs1.Element
		if els, err = LotElements(a.GTIN, lot); err == nil {
			if l, err = h.makeLabel(c, org, els); err == nil {
				lot.Custom = nil
				l.Article, l.Lot = a, lot
			}
		}
	}
	answerLabel(c, l, err, safeName(lot.Code))
}

// Parse POST /api/gs1/parse {"code": "…"}: the elements of a scanned GS1
// code and the article and lot of the organization it names.
func (h *GS1Handler) Parse(c *gin.Context) {
	org, ok := mesOrg(c)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.Code) > 2000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	els, err := gs1.Parse(in.Code)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	out := gin.H{"elements": els, "hri": gs1.HRI(els)}
	if dl, err := gs1.DigitalLink("", els); err == nil {
		out["digital_link"] = dl
	}
	by := map[string]string{}
	for _, e := range els {
		by[e.AI] = e.Value
	}
	if g := by["01"]; g != "" {
		a, err := h.article(c, org, "gtin = $2", g)
		if err != nil {
			mesError(c, err)
			return
		}
		if a != nil {
			out["article"] = a
		}
	}
	if code := by["10"]; code != "" && modules.Enabled(c.Request.Context(), h.DB, org, modules.Traceability) {
		lot, err := h.Store.LotByCode(c.Request.Context(), org, code)
		switch {
		case err == nil:
			lot.Custom = nil
			out["lot"] = lot
		case !errors.Is(err, mes.ErrNotFound):
			mesError(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, out)
}
