package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/customfields"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
	"github.com/ralph/industrial-edge-middleware/internal/qms/qmstest"
)

func TestGS1LabelsAndScan(t *testing.T) {
	db := qmstest.Open(t)
	ctx := context.Background()
	cf := customfields.For(db)
	st := &mes.Store{DB: db, CF: cf}
	arts := &ArticlesHandler{DB: db, CF: cf}
	h := &GS1Handler{DB: db, Store: st}
	id := func(v int64) gin.Params { return gin.Params{{Key: "id", Value: jsonNum(v)}} }

	// An EAN-13 is kept on 14 digits; a wrong check digit is refused.
	if w := forecastCall(t, arts.Create, http.MethodPost, "/api/articles", nil, 1,
		map[string]any{"code": "BISC-1", "gtin": "8012345678908"}); w.Code != http.StatusBadRequest {
		t.Errorf("wrong check digit: %d %s", w.Code, w.Body)
	}
	w := forecastCall(t, arts.Create, http.MethodPost, "/api/articles", nil, 1,
		map[string]any{"code": "BISC-1", "name": "Biscotti", "gtin": "8012345678907"})
	var a Article
	if _ = json.Unmarshal(w.Body.Bytes(), &a); w.Code != http.StatusCreated || a.GTIN != "08012345678907" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := forecastCall(t, arts.Create, http.MethodPost, "/api/articles", nil, 1,
		map[string]any{"code": "BISC-2", "gtin": "08012345678907"}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "GTIN") {
		t.Errorf("same GTIN twice: %d %s", w.Code, w.Body)
	}
	// Another organization may have the same GTIN (it is its own item master).
	if w := forecastCall(t, arts.Create, http.MethodPost, "/api/articles", nil, 2,
		map[string]any{"code": "X", "gtin": "8012345678907"}); w.Code != http.StatusCreated {
		t.Errorf("organization 2: %d %s", w.Code, w.Body)
	}

	// A lot with its dates; a change without them keeps them, "" clears.
	made, exp := "2026-12-01", "2027-12-31"
	lot, err := st.SaveLot(ctx, 1, 0, &mes.Lot{Code: "L2612A", Item: "BISC-1", Kind: "finished", ProductionDate: &made, ExpiryDate: &exp})
	if err != nil {
		t.Fatal(err)
	}
	lot.ProductionDate, lot.ExpiryDate, lot.Quantity = nil, nil, 10
	if lot, err = st.SaveLot(ctx, 1, lot.ID, lot); err != nil || lot.ExpiryDate == nil || *lot.ExpiryDate != exp {
		t.Fatalf("dates kept: %+v %v", lot, err)
	}
	bad := "2026-11-30"
	if _, err := st.SaveLot(ctx, 1, lot.ID, &mes.Lot{Code: "L2612A", ExpiryDate: &bad}); err == nil {
		t.Error("an expiry before the production date was saved")
	}

	w = forecastCall(t, h.LotLabel, http.MethodGet, "/api/traceability/lots/x/gs1", id(lot.ID), 1, nil)
	var l Label
	_ = json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != http.StatusOK || l.HRI != "(01)08012345678907(11)261201(17)271231(10)L2612A" ||
		l.DigitalLink != "https://id.gs1.org/01/08012345678907/10/L2612A?11=261201&17=271231" ||
		!strings.HasPrefix(l.QR, "data:image/png;base64,") || l.GS1128 == "" {
		t.Fatalf("lot label: %d %+v", w.Code, l)
	}
	// Another organization cannot read it.
	if w := forecastCall(t, h.LotLabel, http.MethodGet, "/", id(lot.ID), 2, nil); w.Code != http.StatusNotFound {
		t.Errorf("organization 2 read the label: %d", w.Code)
	}
	// The PNG alone.
	w = forecastCall(t, h.LotLabel, http.MethodGet, "/?format=qr", id(lot.ID), 1, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("png: %d %s", w.Code, w.Header())
	}

	// The organization's resolver and company prefix.
	if w := forecastCall(t, h.SaveSettings, http.MethodPut, "/", nil, 1,
		map[string]any{"company_prefix": "801234", "resolver_url": "http://insecure.example.com"}); w.Code != http.StatusBadRequest {
		t.Errorf("http resolver: %d", w.Code)
	}
	if w := forecastCall(t, h.SaveSettings, http.MethodPut, "/", nil, 1,
		map[string]any{"company_prefix": "801299", "resolver_url": "https://qr.acme.example/"}); w.Code != http.StatusOK {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	w = forecastCall(t, h.ArticleLabel, http.MethodGet, "/", id(a.ID), 1, nil)
	l = Label{}
	_ = json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != http.StatusOK || l.DigitalLink != "https://qr.acme.example/01/08012345678907" || len(l.Warnings) != 1 {
		t.Errorf("article label: %d %+v", w.Code, l)
	}

	// A lot whose item has no GTIN: no label, a clear answer.
	other, _ := st.SaveLot(ctx, 1, 0, &mes.Lot{Code: "RAW-1", Item: "FARINA"})
	if w := forecastCall(t, h.LotLabel, http.MethodGet, "/", id(other.ID), 1, nil); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("no article: %d %s", w.Code, w.Body)
	}

	// Scanning the QR code finds the article and the lot.
	w = forecastCall(t, h.Parse, http.MethodPost, "/", nil, 1, map[string]any{"code": l.DigitalLink + "/10/L2612A?17=271231"})
	var got struct {
		HRI     string        `json:"hri"`
		Article *LabelArticle `json:"article"`
		Lot     *mes.Lot      `json:"lot"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Article == nil || got.Article.Code != "BISC-1" || got.Lot == nil || got.Lot.ID != lot.ID {
		t.Errorf("scan: %d %s", w.Code, w.Body)
	}
	// Organization 2 finds its own article, not organization 1's lot.
	w = forecastCall(t, h.Parse, http.MethodPost, "/", nil, 2, map[string]any{"code": "]C1010801234567890710L2612A"})
	got.Article, got.Lot = nil, nil
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Article == nil || got.Article.Code != "X" || got.Lot != nil {
		t.Errorf("scan in organization 2: %d %s", w.Code, w.Body)
	}
	if w := forecastCall(t, h.Parse, http.MethodPost, "/", nil, 1, map[string]any{"code": "(01)08012345678908"}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad code: %d", w.Code)
	}
}

func jsonNum(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
