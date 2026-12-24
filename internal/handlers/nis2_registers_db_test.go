package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/ralph/industrial-edge-middleware/internal/assessment"
	"github.com/ralph/industrial-edge-middleware/internal/auth"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/compliancetest"
	"github.com/ralph/industrial-edge-middleware/internal/compliance/esign"
	"github.com/ralph/industrial-edge-middleware/internal/db"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/nis2reg"
)

// The registers over HTTP, behind the real authentication and organization
// middleware: who may write, what only a person may do, the signature of an
// approval, a PUT with only what changes.

type regFix struct {
	t      *testing.T
	router *gin.Engine
}

// token signs a session of one of the fixture's users.
func (f *regFix) token(uid int, name, role string, org int) string {
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"user_id": uid, "username": name, "role": role, "org_id": org,
		"exp": time.Now().Add(time.Hour).Unix()}).SignedString(auth.SecretKey)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *regFix) call(tok, method, path string, body interface{}, headers ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	raw, ctype := []byte(nil), "application/json"
	switch b := body.(type) {
	case nil:
	case *bytes.Buffer:
		raw, ctype = b.Bytes(), headers[0]
		headers = headers[1:]
	default:
		raw, _ = json.Marshal(b)
	}
	r := httptest.NewRequestWithContext(context.Background(), method, "/api/nis2-registers"+path, bytes.NewReader(raw))
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Content-Type", ctype)
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func (f *regFix) want(w *httptest.ResponseRecorder, code int, part string) {
	f.t.Helper()
	if w.Code != code || !strings.Contains(w.Body.String(), part) {
		f.t.Errorf("%d %s, want %d with %q", w.Code, w.Body, code, part)
	}
}

func filePart(name, content string) (body *bytes.Buffer, ctype string) {
	body = &bytes.Buffer{}
	m := multipart.NewWriter(body)
	p, _ := m.CreateFormFile("file", name)
	_, _ = p.Write([]byte(content))
	_ = m.Close()
	return body, m.FormDataContentType()
}

func TestNIS2RegistersHTTP(t *testing.T) {
	conn := compliancetest.Open(t, compliancetest.Options{Before: []string{`ALTER TABLE users ADD COLUMN IF NOT EXISTS token_version INT DEFAULT 0`}})
	compliancetest.Exec(t, conn, `CREATE TABLE ot_assets (id BIGSERIAL PRIMARY KEY, org_id INT NOT NULL, name TEXT NOT NULL)`)
	ctx := context.Background()
	db.MigrateAssessment(ctx, conn)
	db.MigrateNIS2Incidents(ctx, conn)
	db.MigrateNIS2Registers(ctx, conn)

	was := Signatures
	Signatures = &esign.Service{DB: conn, Auth: auth.NewService(conn)}
	t.Cleanup(func() { Signatures = was })
	h := &NIS2RegistersHandler{Store: &nis2reg.Store{DB: conn}}
	gin.SetMode(gin.TestMode)
	f := &regFix{t: t, router: gin.New()}
	f.router.Use(esign.Capture())
	g := f.router.Group("/api/nis2-registers", middleware.RequireAuth, AssessmentOrgContext(&assessment.Store{DB: conn}))
	g.GET("/duties", h.Duties)
	g.PUT("/duties/:key/:occurrence", h.PutDuty)
	g.POST("/duties/:key/:occurrence/receipts", h.AddReceipt)
	g.DELETE("/duties/:key/:occurrence/receipts/:id", h.DeleteReceipt)
	g.POST("/documents", h.SaveDocument)
	g.GET("/documents/:id", h.Document)
	g.PUT("/documents/:id", h.SaveDocument)
	g.POST("/documents/:id/versions", h.SaveVersion)
	g.POST("/documents/:id/versions/:vid/file", h.PutVersionFile)
	g.GET("/documents/:id/versions/:vid/file", h.GetVersionFile)
	g.POST("/documents/:id/versions/:vid/approve", h.ApproveVersion)
	g.GET("/suppliers/export", h.ExportSuppliers)
	g.GET("/report.pdf", h.Report)

	compliancetest.Exec(t, conn, `INSERT INTO users (username, password_hash, full_name, role, org_id) SELECT 'dana', password_hash, 'Dana Blu', 'admin', 1 FROM users WHERE id = 1`)
	alice, bob, eve := f.token(1, "alice", "admin", 1), f.token(2, "bob", "user", 1), f.token(3, "eve", "admin", 2)
	mcp := []string{esign.ClientHeader, "mcp"}

	// Reading is for the organization, writing for its managers; a header
	// does not open another organization.
	f.want(f.call(bob, http.MethodGet, "/duties", nil), http.StatusOK, "registration")
	f.want(f.call(eve, http.MethodGet, "/duties", nil, "X-Organization-ID", "1"), http.StatusForbidden, "")
	year := time.Now().UTC().Year()
	duty := fmt.Sprintf("/duties/registration/%d", year)
	f.want(f.call(bob, http.MethodPut, duty, gin.H{"note": "x"}), http.StatusForbidden, "nis2_registers_forbidden")

	// An agent keeps notes; it does not close a duty nor attach its receipt.
	f.want(f.call(alice, http.MethodPut, duty, gin.H{"note": "bozza pronta"}, mcp...), http.StatusOK, "bozza pronta")
	f.want(f.call(alice, http.MethodPut, duty, gin.H{"status": "done"}, mcp...), http.StatusForbidden, esign.CodeNotInteractive)
	f.want(f.call(alice, http.MethodPut, duty, gin.H{"status": "not_applicable", "reason": "x"}, mcp...), http.StatusForbidden, esign.CodeNotInteractive)
	body, ctype := filePart("ricevuta.txt", "prot")
	f.want(f.call(alice, http.MethodPost, duty+"/receipts", body, append([]string{ctype}, mcp...)...), http.StatusForbidden, esign.CodeNotInteractive)
	f.want(f.call(alice, http.MethodPost, duty+"/receipts", body, ctype), http.StatusCreated, "sha256")
	f.want(f.call(alice, http.MethodDelete, duty+"/receipts/1", nil, mcp...), http.StatusForbidden, esign.CodeNotInteractive)
	f.want(f.call(alice, http.MethodPut, duty, gin.H{"status": "done"}), http.StatusOK, `"done_by":"Alice Rossi"`)

	f.approve(alice, bob, eve, mcp)

	w := f.call(bob, http.MethodGet, "/suppliers/export?columns=acn&lang=en", nil)
	f.want(w, http.StatusOK, "Relevance criterion")
	if !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Error("the export is not a download")
	}
	if w = f.call(bob, http.MethodGet, "/report.pdf?format=xlsx", nil); w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "PK") {
		t.Errorf("report: %d %.200s", w.Code, w.Body)
	}
	if w = f.call(bob, http.MethodGet, "/report.pdf?lang=en", nil); w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "%PDF") {
		t.Errorf("report: %d %.200s", w.Code, w.Body)
	}
}

// approve: a document from the draft to the signed approval.
func (f *regFix) approve(alice, bob, eve string, mcp []string) {
	t := f.t
	w := f.call(alice, http.MethodPost, "/documents", gin.H{"doc_type": "incident_plan", "note": "prima stesura"})
	f.want(w, http.StatusCreated, "RS.MA-01")
	w = f.call(alice, http.MethodPut, "/documents/1", gin.H{"next_review_on": "2030-01-01"})
	f.want(w, http.StatusOK, "prima stesura") // what the body leaves out stays
	f.want(w, http.StatusOK, "2030-01-01")
	f.want(f.call(eve, http.MethodGet, "/documents/1", nil), http.StatusNotFound, "")
	f.want(f.call(alice, http.MethodPost, "/documents/1/versions", gin.H{"version": "1.0"}), http.StatusOK, "draft")
	body, ctype := filePart("piano.txt", "contenuto")
	f.want(f.call(alice, http.MethodPost, "/documents/1/versions/1/file", body, ctype), http.StatusCreated, "piano.txt")
	html, htype := filePart("x.html", "<script>")
	f.want(f.call(alice, http.MethodPost, "/documents/1/versions/1/file", html, htype), http.StatusBadRequest, "not accepted")

	const path = "/documents/1/versions/1/approve"
	ap := gin.H{"approver_name": "Consiglio di amministrazione", "approver_role": "Organo di amministrazione"}
	f.want(f.call(bob, http.MethodPost, path, ap), http.StatusForbidden, "nis2_registers_forbidden")
	f.want(f.call(eve, http.MethodPost, path, ap), http.StatusNotFound, "")
	f.want(f.call(alice, http.MethodPost, path, ap, mcp...), http.StatusForbidden, esign.CodeNotInteractive)
	f.want(f.call(alice, http.MethodPost, path, gin.H{}), http.StatusBadRequest, "approver_name")
	f.want(f.call(alice, http.MethodPost, path, ap), http.StatusPreconditionRequired, esign.CodeRequired)
	ap["signature"] = gin.H{"password": compliancetest.Password, "meaning": esign.MeaningApproved, "reason": "verbale 4"}
	// Who wrote the draft does not sign it (the two-person rule of
	// record.approve, on unless the organization changes it).
	f.want(f.call(alice, http.MethodPost, path, ap), http.StatusForbidden, esign.CodeTwoPerson)
	w = f.call(f.token(4, "dana", "admin", 1), http.MethodPost, path, ap)
	f.want(w, http.StatusOK, `"approval_kind":"signature"`)
	f.want(w, http.StatusOK, `"signature_name":"Dana Blu"`)
	f.want(w, http.StatusOK, "verbale 4")
	f.want(f.call(alice, http.MethodPost, path, ap), http.StatusConflict, "nis2_registers_state")
	w = f.call(bob, http.MethodGet, "/documents/1/versions/1/file", nil)
	if w.Body.String() != "contenuto" || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("file: %d %v", w.Code, w.Header())
	}
}
