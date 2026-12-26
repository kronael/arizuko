package chanlib

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
)

type inboundTimeoutTransport struct{ calls int }

func (t *inboundTimeoutTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.calls++
	return nil, context.DeadlineExceeded
}

func TestInboundTimeoutOneAttempt(t *testing.T) {
	transport := &inboundTimeoutTransport{}
	rc := NewRouterClient("http://example.test")
	rc.client = &http.Client{Transport: transport}
	err := rc.postInbound(InboundMsg{ID: "1"})
	if !errors.Is(err, context.DeadlineExceeded) || transport.calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, transport.calls)
	}
}

func TestInboundRepairFailurePreservesFacts(t *testing.T) {
	var registrations int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/channels/register" {
			registrations++
			if registrations == 1 {
				_, _ = w.Write([]byte(`{"ok":true,"token":"old"}`))
				return
			}
			w.Header().Set("Retry-After", "7200")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	rc := NewRouterClient(srv.URL)
	if _, err := rc.Register("tg", srv.URL, nil, nil); err != nil {
		t.Fatal(err)
	}
	failure := retry.FromError(rc.postInbound(InboundMsg{ID: "1"}), time.Now())
	if failure.Kind != "transient" || time.Until(failure.RetryAt) < time.Hour {
		t.Fatalf("repair failure = %+v", failure)
	}
}

func TestInboundUnchangedCredentialStops(t *testing.T) {
	var messages int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/channels/register" {
			_, _ = w.Write([]byte(`{"ok":true,"token":"same"}`))
			return
		}
		messages++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	rc := NewRouterClient(srv.URL)
	if _, err := rc.Register("tg", srv.URL, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := rc.postInbound(InboundMsg{ID: "1"}); !isAuthErr(err) || messages != 1 {
		t.Fatalf("err = %v, messages = %d", err, messages)
	}
}

func TestChunk(t *testing.T) {
	tests := []struct {
		name string
		s    string
		max  int
		want []string
	}{
		{"empty", "", 10, []string{""}},
		{"shorter", "abc", 10, []string{"abc"}},
		{"exact", "abcde", 5, []string{"abcde"}},
		{"two_chunks", "abcdef", 3, []string{"abc", "def"}},
		{"three_chunks", "abcdefgh", 3, []string{"abc", "def", "gh"}},
		{"one_char", "abcdef", 1, []string{"a", "b", "c", "d", "e", "f"}},
		{"unicode_bytes", "aaaa\U0001F600", 5, []string{"aaaa", "\U0001F600"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Chunk(tt.s, tt.max)
			if len(got) != len(tt.want) {
				t.Fatalf("len = %d, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestEnvOr(t *testing.T) {
	k := "CHANLIB_TEST_ENVOR_KEY"

	os.Unsetenv(k)
	if got := core.EnvOr(k, "fallback"); got != "fallback" {
		t.Fatalf("unset: got %q, want fallback", got)
	}

	os.Setenv(k, "val")
	defer os.Unsetenv(k)
	if got := core.EnvOr(k, "fallback"); got != "val" {
		t.Fatalf("set: got %q, want val", got)
	}

	os.Setenv(k, "")
	if got := core.EnvOr(k, "fallback"); got != "fallback" {
		t.Fatalf("empty: got %q, want fallback", got)
	}
}

// The Auth gate's behavior (ES256 service:routd pin; open with nil keyset) is
// covered in auth_test.go via authGate. The legacy CHANNEL_SECRET compare is
// retired, so the secret-gate tests that lived here are gone with it.

func TestWriteJSON(t *testing.T) {
	w := httptest.NewRecorder()
	WriteJSON(w, map[string]string{"hello": "world"})

	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q", ct)
	}
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["hello"] != "world" {
		t.Fatalf("body = %v", got)
	}
}

func TestWriteErr(t *testing.T) {
	w := httptest.NewRecorder()
	WriteErr(w, 403, "forbidden")

	if w.Code != 403 {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q", ct)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["ok"] != false {
		t.Fatalf("ok = %v, want false", got["ok"])
	}
	if got["error"] != "forbidden" {
		t.Fatalf("error = %v", got["error"])
	}
}

func TestPostSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("method = %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content-type = %s", r.Header.Get("Content-Type"))
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth = %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"value":42}`))
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	var out struct{ Value int }
	err := rc.Post("/test", map[string]string{"k": "v"}, "tok", &out)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	if out.Value != 42 {
		t.Fatalf("value = %d, want 42", out.Value)
	}
}

func TestPostNoAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("expected no auth header, got %q", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	var out struct{ OK bool }
	err := rc.Post("/test", nil, "", &out)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
}

func TestPostNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	var out struct{}
	err := rc.Post("/fail", nil, "tok", &out)
	if err == nil {
		t.Fatal("expected error for 500")
	}
	if !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("err = %v", err)
	}
}

func TestPostConnectionError(t *testing.T) {
	rc := NewRouterClient("http://127.0.0.1:1")
	var out struct{}
	err := rc.Post("/fail", nil, "tok", &out)
	if err == nil {
		t.Fatal("expected connection error")
	}
}

func TestRegisterSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/channels/register" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Write([]byte(`{"ok":true,"token":"abc123"}`))
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	tok, err := rc.Register("tg", "http://tg:9001", []string{"tg:"}, map[string]bool{"send_text": true})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if tok != "abc123" {
		t.Fatalf("token = %q, want abc123", tok)
	}
}

func TestRegisterRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":false,"error":"name taken"}`))
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	_, err := rc.Register("tg", "http://tg:9001", nil, nil)
	if err == nil {
		t.Fatal("expected error for rejected register")
	}
	if !strings.Contains(err.Error(), "name taken") {
		t.Fatalf("err = %v", err)
	}
}

func TestSendMessageSuccessFirstTry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	rc.SetToken("tok")
	err := rc.SendMessage(InboundMsg{ID: "1", Content: "hi"})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if c := calls.Load(); c != 1 {
		t.Fatalf("calls = %d, want 1", c)
	}
}

func TestSendMessageDoesNotRetryFailure(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.Write([]byte(`{"ok":false,"error":"busy"}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	rc.SetToken("tok")
	err := rc.SendMessage(InboundMsg{ID: "1", Content: "hi"})
	if err == nil {
		t.Fatal("send succeeded after refusal")
	}
	if c := calls.Load(); c != 1 {
		t.Fatalf("calls = %d, want 1", c)
	}
}

func TestSendMessageBothFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":false,"error":"down"}`))
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	rc.SetToken("tok")
	err := rc.SendMessage(InboundMsg{ID: "1"})
	if err == nil {
		t.Fatal("expected error when both attempts fail")
	}
	if !strings.Contains(err.Error(), "down") {
		t.Fatalf("err = %v", err)
	}
}

// On 401 from /v1/messages (router has auto-deregistered our channel),
// SendMessage must call Register again with the saved params, get a
// fresh token, and retry. Without this the adapter loops forever
// hitting 401 and platform messages back up indefinitely.
func TestSendMessage_401_TriggersReregisterAndRetries(t *testing.T) {
	var sendCalls, registerCalls atomic.Int32
	var firstSendIs401 atomic.Bool
	firstSendIs401.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/channels/register":
			if registerCalls.Add(1) == 1 {
				w.Write([]byte(`{"ok":true,"token":"old-tok"}`))
			} else {
				w.Write([]byte(`{"ok":true,"token":"new-tok"}`))
			}
		case "/v1/messages":
			sendCalls.Add(1)
			if firstSendIs401.Swap(false) {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"ok":false,"error":"invalid token"}`))
				return
			}
			// On retry, succeed
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	if _, err := rc.Register("tg", srv.URL, []string{"telegram:"}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}
	if registerCalls.Load() != 1 {
		t.Fatalf("first register: calls = %d, want 1", registerCalls.Load())
	}

	if err := rc.SendMessage(InboundMsg{ID: "1", Content: "hi"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if sendCalls.Load() != 2 {
		t.Errorf("send calls = %d, want 2 (initial 401 + retry)", sendCalls.Load())
	}
	if registerCalls.Load() != 2 {
		t.Errorf("register calls = %d, want 2 (initial + recovery)", registerCalls.Load())
	}
}

// Adapters call SendMessage from many goroutines while a 401 can trigger a
// concurrent re-register that rewrites token. The token read must be guarded;
// run under -race to catch the data race fixed here.
func TestSendMessage_ConcurrentReregister_NoRace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/channels/register":
			w.Write([]byte(`{"ok":true,"token":"new-tok"}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	rc := NewRouterClient(srv.URL)
	if _, err := rc.Register("tg", srv.URL, []string{"telegram:"}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				rc.SendMessage(InboundMsg{ID: "1", Content: "hi"})
			}
		})
	}
	wg.Go(func() {
		for range 50 {
			rc.reregister(context.Background())
			rc.SetToken("tok")
		}
	})
	wg.Wait()
}

// An adapter OBSERVES its chat, so its "this is a DM" is an answer and has to
// reach the router as one. routd tells an answer from a caller that has no
// classification to give, and it clears `chats.is_group` only for the answer,
// so a false that never left the adapter would leave a chat routd once saw
// misclassified flagged for ever (BUGS L306).
func TestInboundCarriesTheClassificationEvenWhenFalse(t *testing.T) {
	for _, isGroup := range []bool{true, false} {
		raw, err := json.Marshal(InboundMsg{ID: "1", ChatJID: "telegram:user/7", IsGroup: isGroup})
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		got, ok := wire["is_group"]
		if !ok {
			t.Fatalf("is_group=%v never reached the wire: %s", isGroup, raw)
		}
		if got != isGroup {
			t.Errorf("is_group on the wire = %v, want %v", got, isGroup)
		}
	}
}
