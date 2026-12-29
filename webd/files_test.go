package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore/dynstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store/messages"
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

func serviceBearer(t *testing.T, k *auth.SigningKey, sub string) string {
	t.Helper()
	tok, err := k.Sign(auth.TokenClaims{Sub: sub, Typ: "service"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func signingKey(t *testing.T) *auth.SigningKey {
	t.Helper()
	k, err := auth.NewSigningKey("k1")
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestFileIsServedToRoutdOnlyAndExpires(t *testing.T) {
	// chanlib.Auth reads AUTHD_URL once per process, so the gate is tried in a
	// process of its own.
	const child = "WEBD_TEST_FILE_GATE"
	if os.Getenv(child) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1", dyntest.EnvEndpoint+"="+os.Getenv(dynstore.EnvURL))
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
			t.Fatalf("gate run: %v\n%s", err, out)
		}
		return
	}
	k := signingKey(t)
	jwks, err := auth.PublicJWKS(k)
	if err != nil {
		t.Fatal(err)
	}
	authd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(jwks)
	}))
	t.Cleanup(authd.Close)
	t.Setenv("AUTHD_URL", authd.URL)

	s, _ := uploadServer(t)
	id, _ := s.uploads.put("a.txt", "text/plain", []byte("data"), 1<<20)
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
	if c := get(serviceBearer(t, signingKey(t), "service:routd")); c != 401 {
		t.Errorf("a token the keyset does not know: %d, want 401", c)
	}
	if c := get(serviceBearer(t, k, "service:teled")); c != 401 {
		t.Errorf("another service: %d, want 401", c)
	}
	if c := get(serviceBearer(t, k, "service:routd")); c != 200 {
		t.Errorf("routd bearer: %d, want 200", c)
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
		var resp struct {
			Media         *bool
			MediaMaxBytes int64 `json:"media_max_bytes"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp.Media == nil || *resp.Media != on {
			t.Errorf("media = %v, want %v: %s", resp.Media, on, w.Body.String())
		}
		if resp.MediaMaxBytes != 1024 {
			t.Errorf("media_max_bytes = %d, want 1024", resp.MediaMaxBytes)
		}
	}
}

func fetchFile(t *testing.T, s *server, url string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", strings.TrimPrefix(url, "http://webd:8080"), nil)
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, req)
	return rec
}

func TestFetchedFileIsStillServedForRoutdsRetry(t *testing.T) {
	s, mr := uploadServer(t)
	postUpload(s, "same-origin", map[string]string{"topic": "t1"}, t, filePart{"a.txt", "text/plain", "hello"})
	url := mr.sent()[0].Attachments[0].URL
	for i := range 3 {
		if rec := fetchFile(t, s, url); rec.Code != 200 || rec.Body.String() != "hello" {
			t.Fatalf("fetch %d: %d %q", i, rec.Code, rec.Body.String())
		}
	}
}

func TestFileIsServedWithNosniff(t *testing.T) {
	s, mr := uploadServer(t)
	postUpload(s, "same-origin", map[string]string{"topic": "t1"}, t, filePart{"a.html", "text/html", "<b>x</b>"})
	rec := fetchFile(t, s, mr.sent()[0].Attachments[0].URL)
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

func TestFailedSendFreesItsFiles(t *testing.T) {
	s, mr := uploadServer(t)
	mr.srv.Close()
	for range 3 {
		w := postUpload(s, "same-origin", map[string]string{"content": "x", "topic": "t1"}, t, filePart{"a.txt", "text/plain", "hello"})
		if w.Code != 502 {
			t.Fatalf("status %d, want 502", w.Code)
		}
	}
	if n := s.uploads.held; n != 0 {
		t.Errorf("%d bytes held after failed sends", n)
	}
}

func TestExpiredFilesAreFreedWithoutAnotherUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := newUploads()
		if _, ok := u.put("a.txt", "text/plain", []byte("hello"), 1<<20); !ok {
			t.Fatal("put refused")
		}
		time.Sleep(uploadTTL + time.Second)
		synctest.Wait()
		if u.held != 0 || len(u.files) != 0 {
			t.Errorf("held %d bytes in %d files after the hour", u.held, len(u.files))
		}
	})
}

func TestHeldBytesAreCapped(t *testing.T) {
	s, mr := uploadServer(t)
	f := filePart{"a.bin", "application/octet-stream", strings.Repeat("x", 1024)}
	for i := range 2 * maxUploads {
		if w := postUpload(s, "same-origin", map[string]string{"topic": "t1"}, t, f); w.Code != 202 {
			t.Fatalf("send %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	w := postUpload(s, "same-origin", map[string]string{"topic": "t1"}, t, f)
	if w.Code != 413 || errCode(w) != "too_large" {
		t.Fatalf("over the held cap: %d %s", w.Code, w.Body.String())
	}
	if n := len(mr.sent()); n != 2*maxUploads {
		t.Errorf("%d sends reached routd, want %d", n, 2*maxUploads)
	}
}

const routdMarkupText = "\n<attachment path=\"/home/node/media/20261218/a b.txt\" mime=\"text/plain\" filename=\"a b.txt\"/>\n<attachment filename=\"c.bin\" mime=\"x\" unavailable=\"gone\"/>"

func TestReloadShowsThePersonsOwnWordsWithoutRoutdMarkup(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	own := "[Document: a b.txt] please read this"
	_ = messages.PutMessage(st, core.Message{ID: "u1", ChatJID: "web:atlas", Sender: "alice", Name: "Alice",
		Content: own + routdMarkupText, Timestamp: time.Now().Add(-time.Second), Topic: "t1"})
	_ = messages.PutMessage(st, core.Message{ID: "b1", ChatJID: "web:atlas", Content: "I read <attachment x> fine",
		Timestamp: time.Now(), Topic: "t1", BotMsg: true})

	get := func(url string, h http.HandlerFunc) string {
		req := httptest.NewRequest("GET", url, nil)
		req.SetPathValue("folder", "atlas")
		req.Header.Set("X-User-Sub", "alice")
		w := httptest.NewRecorder()
		h(w, req)
		return w.Body.String()
	}
	history := get("/api/groups/atlas/messages?topic=t1", s.handleAPIMessages)
	if strings.Contains(history, "path=") || strings.Contains(history, "unavailable") || !strings.Contains(history, own+`"`) {
		t.Errorf("history shows routd's markup or loses the text: %s", history)
	}
	if !strings.Contains(history, `"content":"I read \u003cattachment x\u003e fine"`) {
		t.Errorf("the agent's own words were cut: %s", history)
	}
	topics := get("/api/groups/atlas/topics", s.handleAPITopics)
	if strings.Contains(topics, "<attachment") || !strings.Contains(topics, own) {
		t.Errorf("conversation list shows the markup: %s", topics)
	}
}
