package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/qms/qmstest"
)

type gs1Fix struct {
	t    *testing.T
	ctx  context.Context
	st   *mes.Store
	arts *ArticlesHandler
	h    *GS1Handler
}

func gs1ID(v int64) gin.Params { return gin.Params{{Key: "id", Value: strconv.FormatInt(v, 10)}} }

func TestGS1LabelsAndScan(t *testing.T) {
	db := qmstest.Open(t)
	cf := customfields.For(db)
	st := &mes.Store{DB: db, CF: cf}
	f := &gs1Fix{t: t, ctx: context.Background(), st: st, arts: &ArticlesHandler{DB: db, CF: cf}, h: &GS1Handler{DB: db, Store: st}}

	a := f.articles()
	lot := f.lotDates()
	digitalLink := f.labels(&a, lot)
	f.scan(digitalLink, lot)
}

// articles: an EAN-13 is kept on 14 digits, a wrong check digit and a
// GTIN taken already in the organization are refused.
func (f *gs1Fix) articles() Article {
	t := f.t
	if w := forecastCall(t, f.arts.Create, http.MethodPost, "/api/articles", nil, 1,
		map[string]any{"code": "BISC-1", "gtin": "8012345678908"}); w.Code != http.StatusBadRequest {
		t.Errorf("wrong check digit: %d %s", w.Code, w.Body)
	}
	w := forecastCall(t, f.arts.Create, http.MethodPost, "/api/articles", nil, 1,
		map[string]any{"code": "BISC-1", "name": "Biscotti", "gtin": "8012345678907"})
	var a Article
	if _ = json.Unmarshal(w.Body.Bytes(), &a); w.Code != http.StatusCreated || a.GTIN != "08012345678907" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	dup := forecastCall(t, f.arts.Create, http.MethodPost, "/api/articles", nil, 1, map[string]any{"code": "BISC-2", "gtin": "08012345678907"})
	if dup.Code != http.StatusConflict || !strings.Contains(dup.Body.String(), "GTIN") {
		t.Errorf("same GTIN twice: %d %s", dup.Code, dup.Body)
	}
	// Another organization may have the same GTIN (it is its own item master).
	if other := forecastCall(t, f.arts.Create, http.MethodPost, "/api/articles", nil, 2,
		map[string]any{"code": "X", "gtin": "8012345678907"}); other.Code != http.StatusCreated {
		t.Errorf("organization 2: %d %s", other.Code, other.Body)
	}
	return a
}

// lotDates: a lot with its dates; a change without them keeps them, an
// expiry before the production date is refused.
func (f *gs1Fix) lotDates() *mes.Lot {
	t := f.t
	made, exp := "2026-12-01", "2027-12-31"
	lot, err := f.st.SaveLot(f.ctx, 1, 0, &mes.Lot{Code: "L2612A", Item: "BISC-1", Kind: "finished", ProductionDate: &made, ExpiryDate: &exp})
	if err != nil {
		t.Fatal(err)
	}
	lot.ProductionDate, lot.ExpiryDate, lot.Quantity = nil, nil, 10
	if lot, err = f.st.SaveLot(f.ctx, 1, lot.ID, lot); err != nil || lot.ExpiryDate == nil || *lot.ExpiryDate != exp {
		t.Fatalf("dates kept: %+v %v", lot, err)
	}
	bad := "2026-11-30"
	if _, serr := f.st.SaveLot(f.ctx, 1, lot.ID, &mes.Lot{Code: "L2612A", ExpiryDate: &bad}); serr == nil {
		t.Error("an expiry before the production date was saved")
	}
	return lot
}

// labels: the lot's and the article's, the settings, a lot without one.
func (f *gs1Fix) labels(a *Article, lot *mes.Lot) string {
	t := f.t
	w := forecastCall(t, f.h.LotLabel, http.MethodGet, "/api/traceability/lots/x/gs1", gs1ID(lot.ID), 1, nil)
	var l Label
	_ = json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != http.StatusOK || l.HRI != "(01)08012345678907(11)261201(17)271231(10)L2612A" ||
		l.DigitalLink != "https://id.gs1.org/01/08012345678907/10/L2612A?11=261201&17=271231" ||
		!strings.HasPrefix(l.QR, "data:image/png;base64,") || l.GS1128 == "" {
		t.Fatalf("lot label: %d %+v", w.Code, l)
	}
	if foreign := forecastCall(t, f.h.LotLabel, http.MethodGet, "/", gs1ID(lot.ID), 2, nil); foreign.Code != http.StatusNotFound {
		t.Errorf("organization 2 read the label: %d", foreign.Code)
	}
	png := forecastCall(t, f.h.LotLabel, http.MethodGet, "/?format=qr", gs1ID(lot.ID), 1, nil)
	if png.Code != http.StatusOK || png.Header().Get("Content-Type") != "image/png" {
		t.Errorf("png: %d %s", png.Code, png.Header())
	}

	if insecure := forecastCall(t, f.h.SaveSettings, http.MethodPut, "/", nil, 1,
		map[string]any{"company_prefix": "801234", "resolver_url": "http://insecure.example.com"}); insecure.Code != http.StatusBadRequest {
		t.Errorf("http resolver: %d", insecure.Code)
	}
	if set := forecastCall(t, f.h.SaveSettings, http.MethodPut, "/", nil, 1,
		map[string]any{"company_prefix": "801299", "resolver_url": "https://qr.acme.example/"}); set.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", set.Code, set.Body)
	}
	w = forecastCall(t, f.h.ArticleLabel, http.MethodGet, "/", gs1ID(a.ID), 1, nil)
	l = Label{}
	_ = json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != http.StatusOK || l.DigitalLink != "https://qr.acme.example/01/08012345678907" || len(l.Warnings) != 1 {
		t.Errorf("article label: %d %+v", w.Code, l)
	}

	// A lot whose item has no GTIN: no label, a clear answer.
	other, _ := f.st.SaveLot(f.ctx, 1, 0, &mes.Lot{Code: "RAW-1", Item: "FARINA"})
	if none := forecastCall(t, f.h.LotLabel, http.MethodGet, "/", gs1ID(other.ID), 1, nil); none.Code != http.StatusUnprocessableEntity {
		t.Errorf("no article: %d %s", none.Code, none.Body)
	}
	return l.DigitalLink
}

type gs1ScanAnswer struct {
	HRI     string        `json:"hri"`
	Article *LabelArticle `json:"article"`
	Lot     *mes.Lot      `json:"lot"`
}

// scan: the QR code finds the article and the lot, in its organization only.
func (f *gs1Fix) scan(digitalLink string, lot *mes.Lot) {
	t := f.t
	w := forecastCall(t, f.h.Parse, http.MethodPost, "/", nil, 1, map[string]any{"code": digitalLink + "/10/L2612A?17=271231"})
	var got gs1ScanAnswer
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Article == nil || got.Article.Code != "BISC-1" || got.Lot == nil || got.Lot.ID != lot.ID {
		t.Errorf("scan: %d %s", w.Code, w.Body)
	}
	w = forecastCall(t, f.h.Parse, http.MethodPost, "/", nil, 2, map[string]any{"code": "]C1010801234567890710L2612A"})
	got = gs1ScanAnswer{}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Article == nil || got.Article.Code != "X" || got.Lot != nil {
		t.Errorf("scan in organization 2: %d %s", w.Code, w.Body)
	}
	if bad := forecastCall(t, f.h.Parse, http.MethodPost, "/", nil, 1, map[string]any{"code": "(01)08012345678908"}); bad.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad code: %d", bad.Code)
	}
}
