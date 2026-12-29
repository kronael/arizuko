package runed

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/groupfolder"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
)

// loginGuest plays ant-login: it dials the turn socket and runs `talk` over it.
func loginGuest(t *testing.T, talk func(conn net.Conn, service string)) FakeRuntime {
	t.Helper()
	return FakeRuntime{Fn: func(_ context.Context, turn Turn) RunResult {
		if turn.Env["ARIZUKO_AGENT"] != "ant-login" || turn.Folder != "" || len(turn.Mounts) != 1 {
			t.Errorf("sign-in turn = %+v, want ant-login with the ipc mount alone", turn)
		}
		var req runedv1.LoginRequest
		if err := json.Unmarshal(turn.Stdin, &req); err != nil {
			t.Errorf("stdin: %v", err)
		}
		conn, err := net.Dial("unix", groupfolder.IpcSocket(turn.Mounts[0].Host))
		if err != nil {
			return RunResult{Outcome: runedv1.OutcomeError, Error: err.Error()}
		}
		defer conn.Close() //nolint:errcheck // test guest
		talk(conn, req.Service)
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
}

func loginServer(t *testing.T, rt Runtime) (*httptest.Server, string) {
	t.Helper()
	_, mgr := newMgr(t, rt, 5)
	if err := os.MkdirAll(mgr.cfg.IpcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewServer(mgr, nil).Handler())
	t.Cleanup(srv.Close)
	return srv, mgr.cfg.IpcDir
}

func post(t *testing.T, url, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func nextEvent(t *testing.T, lines *bufio.Scanner) runedv1.LoginEvent {
	t.Helper()
	var event runedv1.LoginEvent
	if !lines.Scan() {
		t.Fatalf("stream ended early: %v", lines.Err())
	}
	if err := json.Unmarshal(lines.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	return event
}

// A person opens the link, pastes the code, and the stream ends with the
// credential the CLI wrote.
func TestLoginRelaysChallengeCodeAndCredential(t *testing.T) {
	srv, ipcDir := loginServer(t, loginGuest(t, func(conn net.Conn, service string) {
		_, _ = conn.Write([]byte(`{"kind":"challenge","url":"https://x.test/` + service + `"}` + "\n"))
		var code runedv1.LoginCodeRequest
		_ = json.NewDecoder(conn).Decode(&code)
		_ = json.NewEncoder(conn).Encode(runedv1.LoginEvent{Kind: runedv1.LoginDone, Credential: "cred:" + code.Code})
	}))
	resp := post(t, srv.URL+"/v1/logins", `{"service":"agy"}`)
	lines := bufio.NewScanner(resp.Body)
	started := nextEvent(t, lines)
	if started.Kind != runedv1.LoginStarted || started.ID == "" {
		t.Fatalf("first event = %+v", started)
	}
	if got := nextEvent(t, lines); got.URL != "https://x.test/agy" {
		t.Fatalf("challenge = %+v", got)
	}
	if got := post(t, srv.URL+"/v1/logins/"+started.ID+"/code", `{"code":"4/abc"}`); got.StatusCode != http.StatusOK {
		t.Fatalf("code = %d", got.StatusCode)
	}
	if got := nextEvent(t, lines); got.Kind != runedv1.LoginDone || got.Credential != "cred:4/abc" {
		t.Fatalf("last event = %+v", got)
	}
	if lines.Scan() {
		t.Errorf("event after the last one: %s", lines.Text())
	}
	if got := post(t, srv.URL+"/v1/logins/"+started.ID+"/code", `{"code":"late"}`); got.StatusCode != http.StatusNotFound {
		t.Errorf("code after the end = %d, want 404", got.StatusCode)
	}
	if left, _ := filepath.Glob(filepath.Join(ipcDir, ".login-*")); len(left) != 0 {
		t.Errorf("sign-in dirs left behind: %v", left)
	}
}

// A sandbox that dies before it reports still ends the stream with a reason.
func TestLoginReportsAGuestThatNeverConnected(t *testing.T) {
	srv, _ := loginServer(t, FakeRuntime{Fn: func(context.Context, Turn) RunResult {
		return RunResult{Outcome: runedv1.OutcomeError, Error: "no such image"}
	}})
	lines := bufio.NewScanner(post(t, srv.URL+"/v1/logins", `{"service":"codex"}`).Body)
	nextEvent(t, lines)
	if got := nextEvent(t, lines); got.Kind != runedv1.LoginFailed || got.Error != "no such image" {
		t.Fatalf("last event = %+v", got)
	}
}

// Closing the page's request ends the sign-in even while the guest is stuck.
func TestLoginEndsWhenTheCallerLeaves(t *testing.T) {
	closed := make(chan struct{})
	srv, _ := loginServer(t, loginGuest(t, func(conn net.Conn, _ string) {
		_, _ = conn.Read(make([]byte, 1))
		close(closed)
	}))
	resp := post(t, srv.URL+"/v1/logins", `{"service":"codex"}`)
	nextEvent(t, bufio.NewScanner(resp.Body))
	_ = resp.Body.Close()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the sign-in outlived its caller")
	}
}

func TestLoginRefusesAnUnknownService(t *testing.T) {
	srv, _ := loginServer(t, FakeRuntime{})
	if got := post(t, srv.URL+"/v1/logins", `{"service":"gemini"}`); got.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", got.StatusCode)
	}
}

// The user's login file is mounted for the turn, never put in the environment,
// and comes back only when the CLI changed it.
func TestTurnCarriesTheLoginFileAndReturnsTheRefreshedOne(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "operator")
	rt := FakeRuntime{Fn: func(_ context.Context, turn Turn) RunResult {
		if strings.Contains(string(turn.Stdin), "AUTH_JSON") || strings.Contains(string(turn.Stdin), "operator") {
			t.Errorf("stdin carries a login file or the replaced operator key: %s", turn.Stdin)
		}
		for _, m := range turn.Mounts {
			switch m.Container {
			case loginFiles["CODEX_AUTH_JSON"]:
				if err := os.WriteFile(m.Host, []byte(`{"tokens":"new"}`), 0o600); err != nil {
					t.Error(err)
				}
			case loginFiles["AGY_AUTH_JSON"]:
				if data, _ := os.ReadFile(m.Host); string(data) != `{"token":"same"}` {
					t.Errorf("agy login = %s", data)
				}
			}
		}
		return RunResult{Outcome: runedv1.OutcomeOK}
	}}
	_, mgr := newMgr(t, rt, 5)
	mgr.cfg.HostCodexDir = t.TempDir()
	operator := filepath.Join(mgr.cfg.HostCodexDir, codexLoginFile)
	if err := os.WriteFile(operator, []byte(`{"tokens":{"refresh_token":"operator"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := mgr.Run(t.Context(), runedv1.RunRequest{
		Packages: []string{"core"}, Folder: "demo", MessageBatch: "m", TurnID: "t1",
		Secrets: map[string]string{"CODEX_AUTH_JSON": `{"tokens":"old"}`, "AGY_AUTH_JSON": `{"token":"same"}`},
	})
	if err != nil || out.Outcome != runedv1.OutcomeOK {
		t.Fatalf("run = %+v, %v", out, err)
	}
	if want := map[string]string{"CODEX_AUTH_JSON": `{"tokens":"new"}`}; !reflect.DeepEqual(out.Logins, want) {
		t.Errorf("refreshed logins = %v, want %v", out.Logins, want)
	}
	if data, _ := os.ReadFile(operator); !strings.Contains(string(data), "operator") {
		t.Errorf("the user's login replaced the operator's: %s", data)
	}
	ipc, _ := mgr.folders.IpcPath("demo")
	if left, _ := filepath.Glob(filepath.Join(ipc, "*", loginStagePrefix+"*")); len(left) != 0 {
		t.Errorf("staged logins left behind: %v", left)
	}
}

func TestClaudeLoginReplacesTheOperatorKey(t *testing.T) {
	got := mergeSecrets(
		map[string]string{"ANTHROPIC_API_KEY": "operator", "OPENAI_API_KEY": "operator"},
		map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "user"},
	)
	want := map[string]string{"OPENAI_API_KEY": "operator", "CLAUDE_CODE_OAUTH_TOKEN": "user"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("merged = %v, want %v", got, want)
	}
}
