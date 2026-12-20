package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/chanlib/chanstore"
)

// helper: sign a body the way Slack does so handleEvents accepts it.
func signSlack(secret, body string, ts int64) (sig, tsHdr string) {
	tsHdr = strconv.FormatInt(ts, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + tsHdr + ":" + body))
	sig = "v0=" + hex.EncodeToString(mac.Sum(nil))
	return
}

func newTestServer(t *testing.T, secret string) (*server, *bot) {
	t.Helper()
	cfg := config{
		Name:          "slack",
		BotToken:      "xoxb-test",
		SigningSecret: secret,
		ListenURL:     "http://slakd:8080",
		CacheTTL:      time.Minute,
	}
	b := newBotWithBase(cfg, "http://slack.invalid/api")
	st := markStore(t)
	s := newServer(cfg, b, st, b.isConnected, b.LastInboundAt)
	s.now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	b.files = st
	return s, b
}

// URL verification handshake — observed-failure anchor: a misrouted
// challenge during initial setup blocks operator setup entirely.
func TestEvents_URLVerification(t *testing.T) {
	s, _ := newTestServer(t, "shh")
	body := `{"type":"url_verification","challenge":"abc123"}`
	ts := int64(1_700_000_000)
	sig, tsHdr := signSlack("shh", body, ts)

	req := httptest.NewRequest("POST", "/slack/events", bytes.NewBufferString(body))
	req.Header.Set("X-Slack-Signature", sig)
	req.Header.Set("X-Slack-Request-Timestamp", tsHdr)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("code = %d", w.Code)
	}
	if w.Body.String() != "abc123" {
		t.Errorf("body = %q", w.Body.String())
	}
}

// Signing-secret skew rejection — observed-failure anchor: a replayed
// webhook older than 5 minutes must be rejected.
func TestEvents_SignatureSkew(t *testing.T) {
	s, _ := newTestServer(t, "shh")
	body := `{"type":"url_verification","challenge":"x"}`
	// Sign with ts 6 minutes ago.
	ts := int64(1_700_000_000) - 6*60
	sig, tsHdr := signSlack("shh", body, ts)
	req := httptest.NewRequest("POST", "/slack/events", bytes.NewBufferString(body))
	req.Header.Set("X-Slack-Signature", sig)
	req.Header.Set("X-Slack-Request-Timestamp", tsHdr)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 401 {
		t.Errorf("expected 401 on skew, got %d", w.Code)
	}
}

// Signing-secret mismatch rejection.
func TestEvents_SignatureMismatch(t *testing.T) {
	s, _ := newTestServer(t, "shh")
	body := `{"type":"url_verification","challenge":"x"}`
	_, tsHdr := signSlack("different", body, 1_700_000_000)
	req := httptest.NewRequest("POST", "/slack/events", bytes.NewBufferString(body))
	req.Header.Set("X-Slack-Signature", "v0=deadbeef")
	req.Header.Set("X-Slack-Request-Timestamp", tsHdr)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 401 {
		t.Errorf("expected 401 on forged sig, got %d", w.Code)
	}
}

// Missing headers also return 401 — strict, not magical.
func TestEvents_NoHeaders(t *testing.T) {
	s, _ := newTestServer(t, "shh")
	req := httptest.NewRequest("POST", "/slack/events", bytes.NewBufferString(`{}`))
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 401 {
		t.Errorf("expected 401, got %d", w.Code)
	}
}
func TestFileProxy_NotFound(t *testing.T) {
	s, _ := newTestServer(t, "shh")
	req := httptest.NewRequest("GET", "/files/missing", nil)
	req.Header.Set("Authorization", "Bearer chsec")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 404 {
		t.Errorf("status = %d", w.Code)
	}
}

// File proxy must add Authorization: Bearer xoxb upstream — Slack rejects
// url_private fetches without it.
func TestFileProxy_AddsUpstreamAuth(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/pdf")
		w.Write([]byte("pdfdata"))
	}))
	defer upstream.Close()
	s, _ := newTestServer(t, "shh")
	id := chanstore.FileID(upstream.URL + "/private")
	if err := s.chanStore.RecordFileURL(t.Context(), id, upstream.URL+"/private"); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/files/"+id, nil)
	req.Header.Set("Authorization", "Bearer chsec")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
	if gotAuth != "Bearer xoxb-test" {
		t.Errorf("upstream auth = %q (must use SLACK_BOT_TOKEN)", gotAuth)
	}
	if w.Body.String() != "pdfdata" {
		t.Errorf("body = %q", w.Body.String())
	}
}

func TestHealth_Disconnected(t *testing.T) {
	s, b := newTestServer(t, "shh")
	b.connected.Store(false)
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 503 {
		t.Fatalf("status = %d", w.Code)
	}
	var body map[string]any
	json.NewDecoder(w.Body).Decode(&body)
	if body["status"] != "disconnected" {
		t.Errorf("status = %v", body["status"])
	}
}

func TestHealth_OK(t *testing.T) {
	s, b := newTestServer(t, "shh")
	b.connected.Store(true)
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestAckBeforeRouterCompletes(t *testing.T) {
	for path, body := range map[string]string{
		"/slack/events":        string(dmEvent("1700000000.1")),
		"/slack/interactivity": url.Values{"payload": {`{"type":"block_actions","trigger_id":"press","user":{"id":"U42"},"team":{"id":"T012"},"channel":{"id":"C1"},"message":{"ts":"1700.7"},"actions":[{"value":"yes"}]}`}}.Encode(),
	} {
		t.Run(path, func(t *testing.T) {
			mock := newSlackMock()
			defer mock.Close()
			b, _ := setupBot(t, mock)
			entered, release := make(chan struct{}), make(chan struct{})
			routd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				close(entered)
				<-release
				io.WriteString(w, `{"ok":true}`)
			}))
			defer routd.Close()
			b.rc = chanlib.NewRouterClient(routd.URL)
			s := newServer(b.cfg, b, nil, b.isConnected, b.LastInboundAt)
			adapter := httptest.NewServer(s.handler())
			defer adapter.Close()
			defer close(release)
			req, err := http.NewRequest(http.MethodPost, adapter.URL+path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			sig, ts := signSlack(b.cfg.SigningSecret, body, time.Now().Unix())
			req.Header.Set("X-Slack-Signature", sig)
			req.Header.Set("X-Slack-Request-Timestamp", ts)
			ack := make(chan error, 1)
			go func() {
				resp, err := adapter.Client().Do(req)
				if err == nil {
					_, err = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					if resp.StatusCode != 200 {
						err = fmt.Errorf("status %d", resp.StatusCode)
					}
				}
				ack <- err
			}()
			select {
			case <-entered:
			case err := <-ack:
				if err != nil {
					t.Fatal(err)
				}
				select {
				case <-entered:
				case <-time.After(4 * time.Second):
					t.Fatal("router never received event")
				}
				return
			case <-time.After(4 * time.Second):
				t.Fatal("router never received event")
			}
			select {
			case err := <-ack:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Slack received no complete HTTP 200 within 3s while routd was processing the event")
			}
		})
	}
}
