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
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/groupfolder"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/secrets"
)

// loginGuest plays the turn relay and ant-login: the relay drops a probe
// connection first, then the guest dials and runs `talk`.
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
		socket := groupfolder.IpcSocket(turn.Mounts[0].Host)
		uid, _ := container.RunUID()
		if info, err := os.Stat(socket); err != nil || int(info.Sys().(*syscall.Stat_t).Uid) != uid {
			t.Errorf("the relay's uid %d does not own the socket: %v", uid, err)
		}
		probe, err := net.Dial("unix", socket)
		if err != nil {
			t.Error(err)
			return RunResult{Outcome: runedv1.OutcomeError}
		}
		_ = probe.Close()
		conn, err := net.Dial("unix", socket)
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
	const refreshed = `{"tokens":{"refresh_token":"new"}}`
	mounted := map[string]string{}
	rt := FakeRuntime{Fn: func(_ context.Context, turn Turn) RunResult {
		if strings.Contains(string(turn.Stdin), "AUTH_JSON") || strings.Contains(string(turn.Stdin), "operator") {
			t.Errorf("stdin carries a login file or the replaced operator key: %s", turn.Stdin)
		}
		if err := validateGVisorTargets(turn.Mounts); err != nil {
			t.Error(err)
		}
		for _, m := range turn.Mounts {
			for key, guest := range loginFiles {
				if m.Container != guest {
					continue
				}
				data, _ := os.ReadFile(m.Host)
				mounted[key] = string(data)
				if key == "CODEX_AUTH_JSON" {
					if err := os.WriteFile(m.Host, []byte(refreshed), 0o600); err != nil {
						t.Error(err)
					}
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
	logins := map[string]string{"CODEX_AUTH_JSON": `{"tokens":{"refresh_token":"old"}}`, "AGY_AUTH_JSON": `{"token":"same"}`}
	out, err := mgr.Run(t.Context(), runedv1.RunRequest{
		Packages: []string{"core"}, Folder: "demo", MessageBatch: "m", TurnID: "t1", Secrets: logins,
	})
	if err != nil || out.Outcome != runedv1.OutcomeOK {
		t.Fatalf("run = %+v, %v", out, err)
	}
	if !reflect.DeepEqual(mounted, logins) {
		t.Errorf("the guest read %v, want %v", mounted, logins)
	}
	if want := map[string]string{"CODEX_AUTH_JSON": refreshed}; !reflect.DeepEqual(out.Logins, want) {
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

// A CLI killed in mid-write leaves no login behind.
func TestTornLoginFileIsDropped(t *testing.T) {
	for key := range loginFiles {
		for _, torn := range []string{"", "{", "{}", "null", "7"} {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, loginStagePrefix+key), []byte(torn), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := takeLogins(dir, map[string]string{key: "old"}); len(got) != 0 {
				t.Errorf("%s: %q came back as %v", key, torn, got)
			}
		}
	}
}

// Every service of the registry has its CLI in the guest, and the guest none
// the registry lacks.
func TestEveryLoginHasAGuestAdapter(t *testing.T) {
	source, err := os.ReadFile("../ant/src/login-adapters.ts")
	if err != nil {
		t.Fatal(err)
	}
	var adapters, services []string
	for _, match := range regexp.MustCompile(`(?m)^  (\w+): \{\n    argv:`).FindAllStringSubmatch(string(source), -1) {
		adapters = append(adapters, match[1])
	}
	for _, login := range secrets.Logins {
		services = append(services, login.Service)
	}
	if !reflect.DeepEqual(adapters, services) {
		t.Errorf("guest adapters %v, registry %v", adapters, services)
	}
}
