package handlers

import (
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// What arrives must stop before the disk is full, whatever was known of its
// size at the start: the database is usually on the same one.
func TestUploadsLeaveTheDatabaseItsSpace(t *testing.T) {
	h, r, dir := backupRouter(t)
	if err := syscall.Mount("tmpfs", dir, "tmpfs", 0, "size=290m"); err != nil { // 256 are never used
		t.Skipf("cannot make a small disk: %v", err)
	}
	defer func() { _ = syscall.Unmount(dir, 0) }()
	r.POST("/restore", h.ImportRestore)

	// In one request of unknown length, as a script that pipes the file sends.
	body, to := io.Pipe()
	form := multipart.NewWriter(to)
	go func() {
		part, err := form.CreateFormFile("file", "x.sql.gz")
		if err == nil {
			_, err = io.Copy(part, io.LimitReader(zeros{}, 200<<20))
		}
		if err == nil {
			err = form.Close()
		}
		_ = to.CloseWithError(err)
	}()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/restore", body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.ContentLength = -1
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	_ = body.Close()
	if w.Code != http.StatusInsufficientStorage {
		t.Errorf("in one request: %d %s", w.Code, w.Body)
	}

	// In pieces, begun when there was room for all of them.
	u := &upload{id: "u", name: "x.sql.gz", path: h.engine.PartialPath("u"), size: 100 << 20, started: time.Now()}
	if err := os.WriteFile(u.path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.uploads[u.id] = u
	if code, out := call(r, http.MethodPut, "/uploads/u?offset=0", strings.Repeat("x", 1000)); code != http.StatusInsufficientStorage {
		t.Errorf("in pieces: %d %v", code, out)
	}
	if h.upload("u") == nil || u.received != 0 {
		t.Error("the upload is lost: it goes on once there is room")
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("%v left in the folder", left)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
