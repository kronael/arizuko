package main

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	uploadTTL  = time.Hour
	maxUploads = 5
)

type upload struct {
	name, mime string
	data       []byte
}

// uploads holds the files a signed-in person attached until a send fails or an hour passes. held is the bytes in files.
type uploads struct {
	mu    sync.Mutex
	files map[string]upload
	held  int64
}

func newUploads() *uploads {
	return &uploads{files: map[string]upload{}}
}

// put keeps a file and returns its id, or false when it would take the held
// bytes over budget.
func (u *uploads) put(name, mime string, data []byte, budget int64) (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.held+int64(len(data)) > budget {
		return "", false
	}
	id := uuid.NewString()
	u.files[id] = upload{name: name, mime: mime, data: data}
	u.held += int64(len(data))
	time.AfterFunc(uploadTTL, func() { u.drop([]string{id}) })
	return id, true
}

func (u *uploads) get(id string) (upload, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	f, ok := u.files[id]
	return f, ok
}

func (u *uploads) drop(ids []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, id := range ids {
		u.held -= int64(len(u.files[id].data))
		delete(u.files, id)
	}
}

// handleFile serves an upload to routd, which fetches the attachment URL with
// its bearer. A file stays until its hour is up: routd fetches it again when
// its enrichment retries.
func (s *server) handleFile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.uploads.get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", f.mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(f.data)))
	_, _ = w.Write(f.data)
}
