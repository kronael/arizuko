package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store/ingress"
)

func TestSendHTTPFailureKinds(t *testing.T) {
	for _, tc := range []struct {
		code int
		kind string
	}{{400, "permanent"}, {408, "transient"}, {425, "transient"}} {
		resp := &http.Response{StatusCode: tc.code, Header: http.Header{}}
		got := retry.FromError(statusErr(resp, nil), time.Now())
		if got.Kind != tc.kind {
			t.Errorf("status %d: %+v", tc.code, got)
		}
	}
}

func TestRateLimitDeadlines(t *testing.T) {
	now := time.Now()
	reset := now.Add(2 * time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name    string
		headers http.Header
		minimum time.Time
	}{
		{"primary", http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {strconv.FormatInt(reset.Unix(), 10)}}, reset},
		{"secondary", http.Header{}, now.Add(time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: tc.headers}
			failure := retry.FromError(statusErr(resp, nil), now)
			if failure.Kind != "transient" || failure.RetryAt.Before(tc.minimum) {
				t.Fatalf("failure = %+v", failure)
			}
		})
	}
}

func TestUnknownCreateKeepsClaim(t *testing.T) {
	creates := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		creates++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	b := testBot(config{Token: "ghp_test", APIBase: server.URL})
	mux := chanlib.NewAdapterMux("github", []string{"github:"}, b, b.isConnected, b.LastInboundAt, adapterStore(t))
	body := []byte(`{"chat_jid":"github:kronael/arizuko/pr/12","content":"hi","idempotency_key":"unknown"}`)
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/send", bytes.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, body = %s", w.Code, w.Body)
		}
	}
	if creates != 1 {
		t.Fatalf("creates = %d", creates)
	}
}

type testSources []ingress.GitHubSource

type unavailableSources struct{ err error }

func (s unavailableSources) ListGitHubSources(string) ([]ingress.GitHubSource, error) {
	return nil, s.err
}

// Pre-send failures prove that GitHub did not receive a comment.
func TestSendPreflightNotDelivered(t *testing.T) {
	t.Run("source lookup", func(t *testing.T) {
		cause := &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: errors.New("sources unavailable")}
		b := newBot(config{Token: "test"})
		b.sources = unavailableSources{err: cause}
		_, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12", Content: "hi"})
		if !errors.Is(err, chanlib.ErrNotDelivered) || !errors.Is(err, cause) {
			t.Fatalf("error = %v; want not delivered with original cause", err)
		}
	})
	t.Run("invalid thread response", func(t *testing.T) {
		gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Error("preflight failure reached POST")
			}
			_, _ = w.Write([]byte(`{`))
		}))
		defer gh.Close()
		b := testBot(config{Token: "test", APIBase: gh.URL})
		_, err := b.Send(chanlib.SendRequest{
			ChatJID: "github:kronael/arizuko/pr/12", ReplyTo: "gh-rc123", Content: "hi",
		})
		if !errors.Is(err, chanlib.ErrNotDelivered) || !errors.Is(err, chanlib.ErrPermanent) {
			t.Fatalf("error = %v; want permanent and not delivered", err)
		}
	})
}

func (s testSources) ListGitHubSources(string) ([]ingress.GitHubSource, error) { return s, nil }

func testBot(cfg config) *bot {
	b := newBot(cfg)
	b.sources = testSources{{Source: "org/kronael"}}
	return b
}

func TestMain(m *testing.M) { dyntest.Main(m) }

func fakeGitHub(t *testing.T, status int, reply string) (*httptest.Server, *[]*http.Request, *[]string) {
	t.Helper()
	var reqs []*http.Request
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		reqs = append(reqs, r)
		bodies = append(bodies, string(raw))
		if r.URL.Path == "/user" {
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"login":"arizuko-bot"}`))
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs, &bodies
}

func TestSend_PostsComment(t *testing.T) {
	gh, reqs, bodies := fakeGitHub(t, 201, `{"id":777,"html_url":"https://github.com/kronael/arizuko/pull/12#issuecomment-777"}`)
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	id, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12", Content: "looks good"})
	if err != nil || id != "gh-c777" {
		t.Fatalf("Send = %q, %v", id, err)
	}
	r := (*reqs)[0]
	if r.Method != "POST" || r.URL.Path != "/repos/kronael/arizuko/issues/12/comments" {
		t.Errorf("request = %s %s", r.Method, r.URL.Path)
	}
	if r.Header.Get("Authorization") != "Bearer ghp_test" {
		t.Errorf("auth header = %q", r.Header.Get("Authorization"))
	}
	var body map[string]string
	_ = json.Unmarshal([]byte((*bodies)[0]), &body)
	if body["body"] != "looks good" {
		t.Errorf("body = %q", (*bodies)[0])
	}
}

func TestSend_EventNoticeTarget(t *testing.T) {
	const path = "POST /repos/kronael/arizuko/issues/12/comments"
	gh, seen := fakeGitHubAPI(t, map[string]string{path: `{"id":777}`})
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	pr := mapFixture(t, ingress.GitHubSourceRepo, "kronael/arizuko", "pull_request", "pull_request_opened")
	id, err := b.Send(chanlib.SendRequest{ChatJID: pr.ChatJID, Content: "turn failed"})
	if err != nil || id != "gh-c777" || len(*seen) != 1 || (*seen)[0] != path {
		t.Fatalf("PR notice = %q, %v; requests = %v", id, err, *seen)
	}

	*seen = nil
	push := mapFixture(t, ingress.GitHubSourceRepo, "kronael/arizuko", "push", "push")
	_, err = b.Send(chanlib.SendRequest{ChatJID: push.ChatJID, Content: "turn failed"})
	if !errors.Is(err, chanlib.ErrInvalidRequest) {
		t.Fatalf("push notice error = %v, want ErrInvalidRequest", err)
	}
	failure := retry.FromError(err, time.Now())
	if failure.Kind != "permanent" || !strings.Contains(err.Error(), "github:kronael/arizuko") ||
		!strings.Contains(err.Error(), "pr/<n>") || !strings.Contains(err.Error(), "issue/<n>") {
		t.Errorf("push notice failure = %+v, error = %v", failure, err)
	}
	if len(*seen) != 0 {
		t.Errorf("push notice requests = %v, want none", *seen)
	}
}

// fakeGitHubAPI answers only the paths a test names, so a request to any other
// endpoint comes back 404 and the test says which path the code chose.
func fakeGitHubAPI(t *testing.T, bodies map[string]string) (*httptest.Server, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path)
		body, ok := bodies[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
			return
		}
		switch r.Method {
		case "POST":
			w.WriteHeader(http.StatusCreated)
		case "DELETE":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// An answer to an inline review comment lands under its own code line: the
// review-reply endpoint, addressed by the comment that ROOTED the thread,
// which is the only target GitHub accepts.
func TestSend_InlineReviewReplyTargetsThreadRoot(t *testing.T) {
	const root = "POST /repos/kronael/arizuko/pulls/12/comments/5678901200/replies"
	for _, c := range []struct{ name, replyTo, lookup string }{
		{"the turn was anchored on the thread root", "gh-rc5678901200", `{"id":5678901200}`},
		{"the turn was anchored on a reply in the thread", "gh-rc5678901234",
			`{"id":5678901234,"in_reply_to_id":5678901200}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			gh, seen := fakeGitHubAPI(t, map[string]string{
				"GET /repos/kronael/arizuko/pulls/comments/" + strings.TrimPrefix(c.replyTo, "gh-rc"): c.lookup,
				root: `{"id":888}`,
			})
			b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
			id, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12",
				ReplyTo: c.replyTo, Content: "fixed, thanks"})
			if err != nil || id != "gh-rc888" {
				t.Fatalf("Send = %q, %v; requests %v", id, err, *seen)
			}
			if got := (*seen)[len(*seen)-1]; got != root {
				t.Errorf("the reply went to %q, want %q", got, root)
			}
		})
	}
}

// Every other reply stays on the issue-comments endpoint GitHub shares between
// PR and issue conversations, and costs no thread lookup. A review id and an
// issue-comment id name objects in separate spaces, and an issue carries no
// inline thread at all.
func TestSend_OrdinaryCommentTargetsIssueComments(t *testing.T) {
	for _, c := range []struct{ name, jid, replyTo, path string }{
		{"no reply target", "github:kronael/arizuko/pr/12", "", "/repos/kronael/arizuko/issues/12/comments"},
		{"an issue comment on a pr", "github:kronael/arizuko/pr/12", "gh-c4567890123", "/repos/kronael/arizuko/issues/12/comments"},
		{"a review summary", "github:kronael/arizuko/pr/12", "gh-r5678901", "/repos/kronael/arizuko/issues/12/comments"},
		{"the bot's own outbound row", "github:kronael/arizuko/pr/12", "out-9f3a21bc", "/repos/kronael/arizuko/issues/12/comments"},
		{"an issue", "github:kronael/arizuko/issue/3", "gh-c4567890123", "/repos/kronael/arizuko/issues/3/comments"},
		{"a review id on an issue jid", "github:kronael/arizuko/issue/3", "gh-rc5678901200", "/repos/kronael/arizuko/issues/3/comments"},
	} {
		t.Run(c.name, func(t *testing.T) {
			gh, seen := fakeGitHubAPI(t, map[string]string{"POST " + c.path: `{"id":888}`})
			b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
			id, err := b.Send(chanlib.SendRequest{ChatJID: c.jid, ReplyTo: c.replyTo, Content: "x"})
			if err != nil || id != "gh-c888" {
				t.Fatalf("Send = %q, %v; requests %v", id, err, *seen)
			}
			if len(*seen) != 1 || (*seen)[0] != "POST "+c.path {
				t.Errorf("requests = %v, want the one POST %s", *seen, c.path)
			}
		})
	}
}

// A thread GitHub will not show us is reported, never redirected to the
// conversation tab where the reviewer reading the diff would not see it.
func TestSend_UnknownReviewThreadRefused(t *testing.T) {
	gh, seen := fakeGitHubAPI(t, map[string]string{
		"POST /repos/kronael/arizuko/issues/12/comments": `{"id":888}`,
	})
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	_, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12",
		ReplyTo: "gh-rc5678901200", Content: "x"})
	if !errors.Is(err, chanlib.ErrPermanent) {
		t.Errorf("err = %v, want ErrPermanent", err)
	}
	if len(*seen) != 1 {
		t.Errorf("requests = %v, want the lookup alone and no fallback comment", *seen)
	}
}

func TestSend_Refusals(t *testing.T) {
	gh, _, _ := fakeGitHub(t, 422, `{"message":"Validation Failed"}`)
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	if _, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko", Content: "x"}); !errors.Is(err, chanlib.ErrInvalidRequest) {
		t.Errorf("repo-level jid err = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Send(chanlib.SendRequest{ChatJID: "slack:x/channel/y", Content: "x"}); !errors.Is(err, chanlib.ErrInvalidRequest) {
		t.Errorf("foreign jid err = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12", Content: "x"}); !errors.Is(err, chanlib.ErrPermanent) {
		t.Errorf("422 err = %v, want ErrPermanent", err)
	}
	noToken := testBot(config{APIBase: gh.URL})
	if _, err := noToken.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12", Content: "x"}); !errors.Is(err, chanlib.ErrPermanent) {
		t.Errorf("no-token err = %v, want ErrPermanent", err)
	}
	down, _, _ := fakeGitHub(t, 503, `{"message":"unavailable"}`)
	b = testBot(config{Token: "ghp_test", APIBase: down.URL})
	if _, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12", Content: "x"}); err == nil || errors.Is(err, chanlib.ErrNotDelivered) {
		t.Errorf("503 err = %v, want unknown delivery", err)
	}
}

func TestStart_LearnsLogin(t *testing.T) {
	gh, _, _ := fakeGitHub(t, 201, `{}`)
	b := newBot(config{Token: "ghp_test", APIBase: gh.URL})
	if err := b.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.Login() != "arizuko-bot" || !b.isConnected() {
		t.Errorf("login=%q connected=%v", b.Login(), b.isConnected())
	}
	ingress := newBot(config{APIBase: gh.URL})
	if err := ingress.start(context.Background()); err != nil || ingress.Login() != "" || !ingress.isConnected() {
		t.Errorf("ingress-only start: err=%v login=%q connected=%v", err, ingress.Login(), ingress.isConnected())
	}
}

// A transport failure leaves the outcome unknown: the client timeout fires
// after the request body went out, so GitHub may already hold the comment.
// ErrNotDelivered releases the dedup claim and the sweep posts a SECOND
// comment (BUGS L413). Unclassified, the claim stays and routd dead-letters.
func TestSend_TransportFailureIsUnclassified(t *testing.T) {
	block := make(chan struct{})
	gh := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	// LIFO: the handler is released BEFORE Close waits for it to return.
	defer gh.Close()
	defer close(block)
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	b.http = &http.Client{Timeout: 50 * time.Millisecond}
	_, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12", Content: "x"})
	if err == nil {
		t.Fatal("Send reported success on a timeout")
	}
	if errors.Is(err, chanlib.ErrNotDelivered) {
		t.Errorf("timeout err = %v, want unclassified: a lost response may have posted the comment", err)
	}
	if errors.Is(err, chanlib.ErrPermanent) {
		t.Errorf("timeout err = %v, want unclassified: a retry can still deliver it", err)
	}
}

// A GET creates nothing, so a lost response cannot have posted the reply.
// Leaving the thread lookup unclassified holds the dedup claim for a comment
// GitHub never saw, and routd dead-letters it an hour later having posted
// nothing (BUGS L426).
func TestSend_ThreadLookupTimeoutReleasesTheClaim(t *testing.T) {
	block := make(chan struct{})
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			<-block
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":888}`))
	}))
	// LIFO: the handler is released BEFORE Close waits for it to return.
	defer gh.Close()
	defer close(block)
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	b.http = &http.Client{Timeout: 50 * time.Millisecond}

	_, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12",
		ReplyTo: "gh-rc5678901200", Content: "x"})

	if !errors.Is(err, chanlib.ErrNotDelivered) {
		t.Errorf("thread lookup timeout err = %v, want ErrNotDelivered: nothing was posted", err)
	}
}

// GitHub answers a rate limit with 403 as well as 429, and a permanent refusal
// dead-letters the reply at once, so the two 403s must not read the same.
func TestCall_RateLimited403IsRetryable(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers map[string]string
		want    error
	}{
		{"a refused credential", nil, chanlib.ErrPermanent},
		{"a primary rate limit", map[string]string{"X-RateLimit-Remaining": "0"}, chanlib.ErrNotDelivered},
		{"a secondary rate limit", map[string]string{"Retry-After": "60"}, chanlib.ErrNotDelivered},
	} {
		t.Run(c.name, func(t *testing.T) {
			gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range c.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"Forbidden"}`))
			}))
			defer gh.Close()
			b := testBot(config{Token: "ghp_test", APIBase: gh.URL})

			_, err := b.Send(chanlib.SendRequest{ChatJID: "github:kronael/arizuko/pr/12", Content: "x"})

			if !errors.Is(err, c.want) {
				t.Errorf("403 err = %v, want %v", err, c.want)
			}
			if c.want == chanlib.ErrNotDelivered && errors.Is(err, chanlib.ErrPermanent) {
				t.Errorf("403 err = %v is permanent too; the reply dead-letters", err)
			}
		})
	}
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSendFile_PostsTextAsFencedBlock(t *testing.T) {
	gh, reqs, bodies := fakeGitHub(t, 201, `{"id":901}`)
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	path := writeTemp(t, "main.go", []byte("package main\n\n// ``` inside\nfunc main() {}\n"))
	id, err := b.SendFile("github:kronael/arizuko/pr/12", path, "main.go", "the entrypoint", "", "", "", "")
	if err != nil || id != "gh-c901" {
		t.Fatalf("SendFile = %q, %v", id, err)
	}
	if r := (*reqs)[0]; r.Method != "POST" || r.URL.Path != "/repos/kronael/arizuko/issues/12/comments" {
		t.Errorf("request = %s %s", r.Method, r.URL.Path)
	}
	var body map[string]string
	_ = json.Unmarshal([]byte((*bodies)[0]), &body)
	want := "the entrypoint\n\n`main.go`\n\n````go\npackage main\n\n// ``` inside\nfunc main() {}\n````"
	if body["body"] != want {
		t.Errorf("body = %q\nwant   %q", body["body"], want)
	}
}

func TestSendFile_RefusesBeforeAnyRequest(t *testing.T) {
	gh, reqs, _ := fakeGitHub(t, 201, `{"id":1}`)
	b := testBot(config{Token: "ghp_test", APIBase: gh.URL})
	jid := "github:kronael/arizuko/pr/12"

	t.Run("oversize", func(t *testing.T) {
		path := writeTemp(t, "big.txt", []byte(strings.Repeat("x", 65536)))
		_, err := b.SendFile(jid, path, "big.txt", "", "", "", "", "")
		if !errors.Is(err, chanlib.ErrInvalidRequest) {
			t.Fatalf("err = %v, want ErrInvalidRequest", err)
		}
		if !strings.Contains(err.Error(), "github connector") {
			t.Errorf("refusal names no connector tool: %v", err)
		}
	})
	t.Run("fits exactly at the cap", func(t *testing.T) {
		overhead := len(fileComment("a.txt", "", ""))
		path := writeTemp(t, "a.txt", []byte(strings.Repeat("x", 65536-overhead-1)+"\n"))
		if _, err := b.SendFile(jid, path, "a.txt", "", "", "", "", ""); err != nil {
			t.Fatalf("a file that fits was refused: %v", err)
		}
	})
	*reqs = (*reqs)[:0]

	t.Run("binary", func(t *testing.T) {
		for name, data := range map[string][]byte{
			"x.png": {0x89, 'P', 'N', 'G', 0, 1, 2},
			"x.bin": {0xff, 0xfe, 'a'},
		} {
			path := writeTemp(t, name, data)
			_, err := b.SendFile(jid, path, name, "", "", "", "", "")
			if !errors.Is(err, chanlib.ErrUnsupported) {
				t.Fatalf("%s: err = %v, want Unsupported", name, err)
			}
			if !strings.Contains(err.Error(), "github connector") {
				t.Errorf("%s: refusal names no connector tool: %v", name, err)
			}
		}
	})
	if len(*reqs) != 0 {
		t.Errorf("refusals made %d request(s) to GitHub", len(*reqs))
	}
}

func TestSendFile_WithoutTokenIsUnsupported(t *testing.T) {
	b := newBot(config{})
	_, err := b.SendFile("github:kronael/arizuko/pr/12", "x.txt", "x.txt", "", "", "", "", "")
	if !errors.Is(err, chanlib.ErrUnsupported) {
		t.Fatalf("err = %v, want Unsupported", err)
	}
}
