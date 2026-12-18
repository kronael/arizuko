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
	expires    time.Time
}

// uploads holds the files a signed-in person attached, for routd's enrichment
// to fetch once. A file is gone an hour after it arrived.
type uploads struct {
	mu    sync.Mutex
	files map[string]upload
	now   func() time.Time
}

func newUploads() *uploads {
	return &uploads{files: map[string]upload{}, now: time.Now}
}

func (u *uploads) put(name, mime string, data []byte) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.now()
	for id, f := range u.files {
		if !now.Before(f.expires) {
			delete(u.files, id)
		}
	}
	id := uuid.NewString()
	u.files[id] = upload{name: name, mime: mime, data: data, expires: now.Add(uploadTTL)}
	return id
}

func (u *uploads) get(id string) (upload, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	f, ok := u.files[id]
	if ok && !u.now().Before(f.expires) {
		delete(u.files, id)
		return upload{}, false
	}
	return f, ok
}

// handleFile serves an upload to routd, which fetches the attachment URL with
// its bearer.
func (s *server) handleFile(w http.ResponseWriter, r *http.Request) {
	f, ok := s.uploads.get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", f.mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(f.data)))
	_, _ = w.Write(f.data)
}
