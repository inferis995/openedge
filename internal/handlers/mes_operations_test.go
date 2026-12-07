package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
	"github.com/ralph/industrial-edge-middleware/internal/mes"
)

// A connector's secret (an ERP token, SAP's password) cannot be stored
// without ENCRYPTION_KEY: 409, with a code the UI can tell.
func TestMESErrorMissingEncryptionKeyIs409(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, c := range []struct {
		err  error
		code int
	}{
		{fmt.Errorf("encrypting the secret: %w", crypto.ErrNoEncryptionKey), http.StatusConflict},
		{&mes.ConflictError{Msg: "busy"}, http.StatusConflict},
		{mes.ErrNotFound, http.StatusNotFound},
		{fmt.Errorf("boom"), http.StatusInternalServerError},
	} {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		mesError(ctx, c.err)
		if w.Code != c.code {
			t.Errorf("%v: %d, want %d", c.err, w.Code, c.code)
		}
	}
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	mesError(ctx, crypto.ErrNoEncryptionKey)
	if !strings.Contains(w.Body.String(), "encryption_key_missing") {
		t.Errorf("body %s", w.Body.String())
	}
}
