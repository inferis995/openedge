package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/backup"
)

func backupRouter(t *testing.T) (*BackupHandler, *gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	h := NewBackupHandler(nil, &backup.Engine{Dir: dir})
	r := gin.New()
	r.POST("/uploads", h.StartUpload)
	r.PUT("/uploads/:id", h.AppendUpload)
	r.DELETE("/uploads/:id", h.CancelUpload)
	r.POST("/start", h.StartRestore)
	r.POST("/files/:filename/link", h.DownloadLink)
	r.GET("/backup-download/:ticket", h.DownloadByLink)
	return h, r, dir
}

func call(r http.Handler, method, url, body string) (int, map[string]any) {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), method, url, strings.NewReader(body)))
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// A connection that drops must cost one piece, not the whole file, and a
// piece sent twice must not end up in it twice.
func TestUploadInPieces(t *testing.T) {
	h, r, dir := backupRouter(t)
	content := bytes.Repeat([]byte("0123456789"), 100)
	code, up := call(r, http.MethodPost, "/uploads", fmt.Sprintf(`{"filename":"../../etc/x.sql.gz","size_bytes":%d}`, len(content)))
	if code != http.StatusCreated {
		t.Fatalf("start: %d %v", code, up)
	}
	id := up["id"].(string)
	put := func(offset int, piece []byte) (int, float64) {
		t.Helper()
		code, out := call(r, http.MethodPut, fmt.Sprintf("/uploads/%s?offset=%d", id, offset), string(piece))
		n, _ := out["received"].(float64)
		return code, n
	}
	if code, n := put(0, content[:400]); code != http.StatusOK || n != 400 {
		t.Fatalf("first piece: %d, %v received", code, n)
	}
	for _, offset := range []int{0, 300, 500} {
		if code, n := put(offset, content[:100]); code != http.StatusConflict || n != 400 {
			t.Errorf("a piece at %d: %d, %v received", offset, code, n)
		}
	}
	if code, out := call(r, http.MethodPost, "/start", `{"upload":"`+id+`"}`); code != http.StatusConflict {
		t.Errorf("restoring half a file: %d %v", code, out)
	}
	if code, _ := put(400, append(content[400:len(content):len(content)], 'x')); code != http.StatusRequestEntityTooLarge {
		t.Errorf("more than announced: %d", code)
	}
	if code, n := put(400, content[400:]); code != http.StatusOK || n != float64(len(content)) {
		t.Fatalf("the rest: %d, %v received", code, n)
	}
	u := h.upload(id)
	if filepath.Dir(u.path) != dir || u.name != "x.sql.gz" {
		t.Errorf("written to %s as %s", u.path, u.name)
	}
	if got, err := os.ReadFile(u.path); err != nil || !bytes.Equal(got, content) {
		t.Errorf("the file is not what was sent (%d bytes, %v)", len(got), err)
	}
	if code, _ := call(r, http.MethodDelete, "/uploads/"+id, ""); code != http.StatusNoContent {
		t.Errorf("cancel: %d", code)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("%v left in the folder", left)
	}
	if code, _ := put(len(content), nil); code != http.StatusNotFound {
		t.Errorf("a piece after the end: %d", code)
	}
}

func TestUploadLimit(t *testing.T) {
	_, r, _ := backupRouter(t)
	t.Setenv("BACKUP_UPLOAD_MAX_GB", "1")
	code, out := call(r, http.MethodPost, "/uploads", fmt.Sprintf(`{"filename":"x.sql.gz","size_bytes":%d}`, 1<<30+1))
	if msg, _ := out["error"].(string); code != http.StatusRequestEntityTooLarge || !strings.Contains(msg, "BACKUP_UPLOAD_MAX_GB") {
		t.Errorf("%d %v", code, out)
	}
	if code, _ := call(r, http.MethodPost, "/uploads", `{"filename":"x.sql.gz"}`); code != http.StatusBadRequest {
		t.Errorf("no size: %d", code)
	}
}

// The body of a restore can hold a private key: no answer repeats it.
func TestRestoreRequestIsNotQuoted(t *testing.T) {
	_, r, _ := backupRouter(t)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/start", strings.NewReader(`{"identity": AGE-SECRET-KEY-1XYZ}`)))
	if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "AGE") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestDownloadLinkUnknown(t *testing.T) {
	h, r, _ := backupRouter(t)
	for _, name := range []string{"nothing.sql.gz", "..%2F..%2Fetc%2Fpasswd", "openedge_x_20260101_000000.sql.gz"} {
		if code, _ := call(r, http.MethodPost, "/files/"+name+"/link", ""); code != http.StatusBadRequest && code != http.StatusNotFound {
			t.Errorf("a link to %s: %d", name, code)
		}
	}
	if len(h.tickets) != 0 {
		t.Errorf("tickets: %v", h.tickets)
	}
	if code, _ := call(r, http.MethodGet, "/backup-download/"+randomID(), ""); code != http.StatusNotFound {
		t.Errorf("an invented address: %d", code)
	}
}

func TestIntervalOf(t *testing.T) {
	for cron, want := range map[string]string{
		"0 */6 * * *": "6h", "0 */12 * * *": "12h", "0 3 * * *": "24h", "30 22 * * *": "24h", "0 3 * * 0": "7d",
		"0 3 * * 1-5": "custom", "0 */4 * * *": "custom", "0 3 1 * *": "custom", "": "custom",
	} {
		if got := intervalOf(cron); got != want {
			t.Errorf("%q: %s, want %s", cron, got, want)
		}
	}
}
