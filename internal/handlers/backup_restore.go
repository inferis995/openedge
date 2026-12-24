package handlers

import (
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ralph/industrial-edge-middleware/internal/audit"
	"github.com/ralph/industrial-edge-middleware/internal/backup"
)

// A backup is uploaded in pieces: a file of gigabytes in one request meets the
// body limit or the time limit of some proxy on the way (nginx, Traefik,
// Cloudflare: not all of them are ours), and starts again from nothing when
// the connection drops. POST /system/restore still takes it whole.
const chunkBytes = 8 << 20

// upload is a file being received.
type upload struct {
	mu       sync.Mutex
	id, name string
	path     string
	size     int64
	received int64
	started  time.Time
}

// maxUpload is the largest file accepted, compressed. The free space of the
// folder is checked too.
func maxUpload() int64 {
	if n, err := strconv.ParseInt(os.Getenv("BACKUP_UPLOAD_MAX_GB"), 10, 64); err == nil && n > 0 && n < 1<<20 {
		return n << 30
	}
	return 100 << 30
}

// uploadName is the name the administrator knows the file by, for messages
// and records; it is never a path here.
func uploadName(s string) string {
	s = filepath.Base(strings.ReplaceAll(strings.TrimSpace(s), `\`, "/"))
	if s == "." || s == "/" {
		s = "upload"
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// StartUpload prepares to receive a backup.
func (h *BackupHandler) StartUpload(c *gin.Context) {
	audit.Skip(c)
	var req struct {
		Filename string `json:"filename"`
		Size     int64  `json:"size_bytes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Size <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "filename and size_bytes are required"})
		return
	}
	if req.Size > maxUpload() {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "The file is larger than " + backup.HumanBytes(uint64(maxUpload())) +
			" (BACKUP_UPLOAD_MAX_GB in .env). It can also be copied into the backup folder of the server and restored from the list."})
		return
	}
	h.engine.CleanPartials()
	if err := h.engine.Room(req.Size); err != nil {
		backupError(c, err)
		return
	}
	u := &upload{id: randomID()[:32], name: uploadName(req.Filename), size: req.Size, started: time.Now()}
	u.path = h.engine.PartialPath(u.id)
	f, err := os.OpenFile(u.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		backupError(c, err)
		return
	}
	_ = f.Close()
	h.mu.Lock()
	for id, old := range h.uploads {
		if time.Since(old.started) > 24*time.Hour {
			delete(h.uploads, id)
		}
	}
	h.uploads[u.id] = u
	h.mu.Unlock()
	c.JSON(http.StatusCreated, gin.H{"id": u.id, "chunk_bytes": chunkBytes, "received": 0})
}

func (h *BackupHandler) upload(id string) *upload {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.uploads[id]
}

// AppendUpload receives the next piece: the body, to be written at ?offset. A
// piece at another offset is refused with how much is here, so that whoever
// sends goes on from there.
func (h *BackupHandler) AppendUpload(c *gin.Context) {
	audit.Skip(c)
	u := h.upload(c.Param("id"))
	if u == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "This upload is over or never started: start again"})
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	long(c)
	offset, err := strconv.ParseInt(c.Query("offset"), 10, 64)
	if err != nil || offset != u.received {
		drain(c)
		c.JSON(http.StatusConflict, gin.H{"error": "The piece is not the next one", "received": u.received})
		return
	}
	// There was room when it started, maybe hours ago.
	if err = h.engine.Room(u.size - offset); err != nil {
		drain(c)
		backupError(c, err)
		return
	}
	f, err := os.OpenFile(u.path, os.O_WRONLY, 0o600)
	if err != nil {
		backupError(c, err)
		return
	}
	defer func() { _ = f.Close() }()
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		backupError(c, err)
		return
	}
	// One byte more than expected tells a file larger than announced.
	n, err := io.Copy(f, io.LimitReader(c.Request.Body, min(u.size-offset, 4*chunkBytes)+1))
	tooLarge := offset+n > u.size || n > 4*chunkBytes
	if err != nil || tooLarge {
		// Nothing of a refused piece may stay behind the next one.
		if terr := f.Truncate(offset); terr != nil {
			backupError(c, terr)
			return
		}
	}
	if err == nil && tooLarge {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "The piece is too large, or the file is not the one announced", "received": u.received})
		return
	}
	if err != nil {
		log.Printf("[BACKUP] receiving %s: %v", u.name, err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "The piece did not arrive whole", "received": u.received})
		return
	}
	u.received += n
	c.JSON(http.StatusOK, gin.H{"received": u.received})
}

// drain reads a piece that is refused: a browser still sending it takes the
// closed connection for a network error, and never sees the answer.
func drain(c *gin.Context) { _, _ = io.Copy(io.Discard, io.LimitReader(c.Request.Body, 4*chunkBytes)) }

// CancelUpload forgets an upload.
func (h *BackupHandler) CancelUpload(c *gin.Context) {
	audit.Skip(c)
	if u := h.take(c.Param("id")); u != nil {
		_ = os.Remove(u.path)
	}
	c.Status(http.StatusNoContent)
}

// take removes an upload from the list, for whoever uses its file.
func (h *BackupHandler) take(id string) *upload {
	h.mu.Lock()
	defer h.mu.Unlock()
	u := h.uploads[id]
	delete(h.uploads, id)
	return u
}

// StartRestore restores a backup of the folder (file), of the S3 storage
// (remote) or just uploaded (upload). The answer comes at once; Status tells
// how it goes.
func (h *BackupHandler) StartRestore(c *gin.Context) {
	var req struct {
		File     string `json:"file"`
		Remote   string `json:"remote"`
		Upload   string `json:"upload"`
		Identity string `json:"identity"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		// Not the decoder's message: it can quote the private key.
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request"})
		return
	}
	_, by := recipesActor(c)
	src := backup.Source{File: req.File, Remote: req.Remote}
	switch {
	case req.Upload != "":
		u := h.upload(req.Upload)
		if u == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "This upload is over or never started: start again"})
			return
		}
		u.mu.Lock()
		whole := u.received == u.size
		u.mu.Unlock()
		if !whole {
			c.JSON(http.StatusConflict, gin.H{"error": "The upload is not complete"})
			return
		}
		src = backup.Source{Upload: u.path, Name: u.name}
	case req.File == "" && req.Remote == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "file, remote or upload is required"})
		return
	}
	job, _, err := h.engine.Restore(src, req.Identity, by)
	if err != nil {
		// The upload is still there: a wrong key is typed again.
		backupError(c, err)
		return
	}
	h.take(req.Upload)
	c.JSON(http.StatusAccepted, job)
}

// ImportRestore receives a whole backup in one multipart request (file, and
// identity when it is encrypted), restores it and answers with the result.
func (h *BackupHandler) ImportRestore(c *gin.Context) {
	long(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUpload()+1<<20)
	parts, err := c.Request.MultipartReader()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A multipart form with a file field is required"})
		return
	}
	if err = h.engine.Room(max(c.Request.ContentLength, 0)); err != nil {
		backupError(c, err)
		return
	}
	h.engine.CleanPartials()
	path := h.engine.PartialPath(randomID()[:32])
	name, identity := "", ""
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	for {
		var p *multipart.Part
		if p, err = parts.NextPart(); errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			switch p.FormName() {
			case "file":
				name = uploadName(p.FileName())
				_, _, err = backup.Receive(path, p)
			case "identity":
				var b []byte
				b, err = io.ReadAll(io.LimitReader(p, 64<<10))
				identity = string(b)
			}
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "The file is too large (BACKUP_UPLOAD_MAX_GB in .env)"})
				return
			}
			if errors.Is(err, backup.ErrNoSpace) {
				backupError(c, err)
				return
			}
			log.Printf("[BACKUP] receiving a backup: %v", err)
			c.JSON(http.StatusBadRequest, gin.H{"error": "The file did not arrive whole"})
			return
		}
	}
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file uploaded"})
		return
	}
	_, by := recipesActor(c)
	job, done, err := h.engine.Restore(backup.Source{Upload: path, Name: name}, identity, by)
	keep = err == nil // the engine's now
	if ended, ok := h.answer(c, job, done, err); ok {
		c.JSON(http.StatusOK, gin.H{"message": "Restore completed successfully", "job": ended})
	}
}

// PostRestore makes the services read the database again and starts core-api
// again. A restore does it by itself: this is for a database changed by other
// means (scripts/restore.sh does it too).
func (h *BackupHandler) PostRestore(c *gin.Context) {
	if h.engine.Restored == nil {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Not available"})
		return
	}
	_, by := recipesActor(c)
	h.engine.Record(c.Request.Context(), "services_restarted", "", by, c.ClientIP(), "")
	c.JSON(http.StatusOK, gin.H{"message": "Services are reloading", "steps": []gin.H{
		{"name": "drivers", "status": "reloading"}, {"name": "engine-historian", "status": "reloading"}, {"name": "core-api", "status": "restarting"},
	}})
	h.engine.Restored()
}
