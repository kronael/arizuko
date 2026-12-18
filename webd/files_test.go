package main

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/auth"
)

type filePart struct{ name, mime, data string }

func multipartBody(t *testing.T, fields map[string]string, files ...filePart) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		h := map[string][]string{
			"Content-Disposition": {`form-data; name="file"; filename="` + f.name + `"`},
			"Content-Type":        {f.mime},
		}
		pw, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(pw, f.data)
	}
	_ = mw.Close()
	return mw.FormDataContentType(), &buf
}

func uploadServer(t *testing.T) (*server, *mockRouter) {
	s, mr, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	s.cfg.mediaEnabled = true
	s.cfg.mediaMaxBytes = 1024
	s.cfg.listenURL = "http://webd:8080"
	return s, mr
}

func postUpload(s *server, site string, fields map[string]string, t *testing.T, files ...filePart) *httptest.ResponseRecorder {
	ct, body := multipartBody(t, fields, files...)
	req := httptest.NewRequest("POST", "/api/groups/atlas/messages", body)
	req.SetPathValue("folder", "atlas")
	req.Header.Set("X-User-Sub", "alice")
	req.Header.Set("Content-Type", ct)
	if site != "" {
		req.Header.Set("Sec-Fetch-Site", site)
	}
	w := httptest.NewRecorder()
	s.handleAPIMessagesPost(w, req)
	return w
}

func errCode(w *httptest.ResponseRecorder) string {
	var e struct{ Error string }
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	return e.Error
}

func TestUploadReachesRoutdAsAnAttachmentURL(t *testing.T) {
	s, mr := uploadServer(t)
	w := postUpload(s, "same-origin", map[string]string{"content": "see this", "topic": "t1"}, t,
		filePart{"notes.txt", "text/plain", "hello file"})
	if w.Code != 202 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	sent := mr.sent()
	if len(sent) != 1 || len(sent[0].Attachments) != 1 {
		t.Fatalf("routd got %+v, want one message with one attachment", sent)
	}
	att := sent[0].Attachments[0]
	if att.Filename != "notes.txt" || att.Mime != "text/plain" || !strings.HasPrefix(att.URL, "http://webd:8080/files/") {
		t.Errorf("attachment = %+v", att)
	}
	if sent[0].Content != "[Document: notes.txt] see this" || sent[0].Topic != "t1" {
		t.Errorf("content %q topic %q", sent[0].Content, sent[0].Topic)
	}

	path := strings.TrimPrefix(att.URL, "http://webd:8080")
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	if rec.Code != 200 || rec.Body.String() != "hello file" || rec.Header().Get("Content-Type") != "text/plain" {
		t.Errorf("fetch: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}

func TestUploadWithoutTextAndWithSeveralFiles(t *testing.T) {
	s, mr := uploadServer(t)
	w := postUpload(s, "same-origin", map[string]string{"topic": "t1"}, t,
		filePart{"a.png", "image/png", "A"}, filePart{"b.pdf", "application/pdf", "B"})
	if w.Code != 202 {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	got := mr.sent()[0]
	if got.Content != "[Document: a.png] [Document: b.pdf]" || len(got.Attachments) != 2 {
		t.Errorf("got %q with %d attachments", got.Content, len(got.Attachments))
	}
	if w := postUpload(s, "same-origin", map[string]string{"topic": "t1"}, t); w.Code != 400 || errCode(w) != "content_required" {
		t.Errorf("no text and no file: %d %s", w.Code, w.Body.String())
	}
}

func routdBearer(t *testing.T, sub string) (*auth.KeySet, string) {
	t.Helper()
	k, err := auth.NewSigningKey("k1")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := k.Sign(auth.TokenClaims{Sub: sub, Typ: "service"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return auth.NewKeySet(map[string]*ecdsa.PublicKey{"k1": &k.Priv.PublicKey}), tok
}

func TestFileIsServedToRoutdOnlyAndExpires(t *testing.T) {
	s, _ := uploadServer(t)
	ks, tok := routdBearer(t, "service:routd")
	_, other := routdBearer(t, "service:routd")
	_, teled := routdBearer(t, "service:teled")
	s.ks = ks
	now := time.Now()
	s.uploads.now = func() time.Time { return now }
	id := s.uploads.put("a.txt", "text/plain", []byte("data"))
	h := s.handler()
	get := func(bearer string) int {
		req := httptest.NewRequest("GET", "/files/"+id, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := get(""); c != 401 {
		t.Errorf("no bearer: %d, want 401", c)
	}
	if c := get(other); c != 401 {
		t.Errorf("a token the keyset does not know: %d, want 401", c)
	}
	if c := get(teled); c != 401 {
		t.Errorf("another service: %d, want 401", c)
	}
	if c := get(tok); c != 200 {
		t.Errorf("routd bearer: %d, want 200", c)
	}
	now = now.Add(uploadTTL - time.Second)
	if c := get(tok); c != 200 {
		t.Errorf("just before expiry: %d, want 200", c)
	}
	now = now.Add(2 * time.Second)
	if c := get(tok); c != 404 {
		t.Errorf("after expiry: %d, want 404", c)
	}
}

func TestUploadOverTheCapIs413AndSendsNothing(t *testing.T) {
	s, mr := uploadServer(t)
	w := postUpload(s, "same-origin", map[string]string{"content": "keep me", "topic": "t1"}, t,
		filePart{"big.bin", "application/octet-stream", strings.Repeat("x", 1025)})
	if w.Code != 413 || errCode(w) != "too_large" || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("over cap: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "big.bin") {
		t.Errorf("the message does not name the file: %s", w.Body.String())
	}
	if n := len(mr.sent()); n != 0 {
		t.Errorf("%d refused sends reached routd", n)
	}
	if w := postUpload(s, "same-origin", map[string]string{"topic": "t1"}, t,
		filePart{"ok.bin", "application/octet-stream", strings.Repeat("x", 1024)}); w.Code != 202 {
		t.Errorf("a file at the cap: %d, want 202", w.Code)
	}
}

func TestUploadRefusals(t *testing.T) {
	s, mr := uploadServer(t)
	f := filePart{"a.txt", "text/plain", "A"}
	fields := map[string]string{"content": "hi", "topic": "t1"}
	for name, site := range map[string]string{"no fetch metadata": "", "same-site": "same-site", "cross-site": "cross-site"} {
		if w := postUpload(s, site, fields, t, f); w.Code != 403 || errCode(w) != "cross_site" {
			t.Errorf("%s: %d %s, want 403 cross_site", name, w.Code, w.Body.String())
		}
	}
	files := make([]filePart, maxUploads+1)
	for i := range files {
		files[i] = f
	}
	if w := postUpload(s, "same-origin", fields, t, files...); w.Code != 400 || errCode(w) != "too_many_files" {
		t.Errorf("six files: %d %s", w.Code, w.Body.String())
	}
	s.cfg.mediaEnabled = false
	if w := postUpload(s, "same-origin", fields, t, f); w.Code != 415 || errCode(w) != "media_off" {
		t.Errorf("media off: %d %s", w.Code, w.Body.String())
	}
	if n := len(mr.sent()); n != 0 {
		t.Errorf("%d refused sends reached routd", n)
	}
}

func TestGuestPostRefusesMultipart(t *testing.T) {
	s, mr, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	s.cfg.mediaEnabled = true
	tok := seedChatToken(t, st, "atlas")
	ct, body := multipartBody(t, map[string]string{"content": "hi"}, filePart{"a.txt", "text/plain", "A"})
	req := httptest.NewRequest("POST", "/chat/"+tok, body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType || errCode(rec) != "media_off" {
		t.Errorf("guest multipart: %d %s, want 415", rec.Code, rec.Body.String())
	}
	if n := len(mr.sent()); n != 0 {
		t.Errorf("%d guest sends reached routd", n)
	}
}

func TestAPIGroupsReportsMedia(t *testing.T) {
	s, _ := uploadServer(t)
	for _, on := range []bool{true, false} {
		s.cfg.mediaEnabled = on
		req := httptest.NewRequest("GET", "/api/groups", nil)
		req.Header.Set("X-User-Sub", "alice")
		w := httptest.NewRecorder()
		s.handleAPIGroups(w, req)
		var resp struct{ Media *bool }
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp.Media == nil || *resp.Media != on {
			t.Errorf("media = %v, want %v: %s", resp.Media, on, w.Body.String())
		}
	}
}
