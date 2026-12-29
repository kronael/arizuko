package routd

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/secrets"
)

type loginRunner struct {
	req    runedv1.RunRequest
	during func()
	out    runedv1.RunOutcome
}

func (r *loginRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	r.req = req
	if r.during != nil {
		r.during()
	}
	return r.out, nil
}

// A linked chat's turn carries the account's login and reaches its vendor; the
// token the CLI refreshed replaces the stored one.
func TestLinkedSenderUsesAndRefreshesTheAccountLogin(t *testing.T) {
	db := memDB(t)
	db.SetSecretKeys([]byte("k"))
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	if err := onboarding.Pair(db.Store, "telegram:user/42", "google:alice"); err != nil {
		t.Fatal(err)
	}
	put := func(value string) {
		t.Helper()
		if err := secrets.PutSecretRow(db.Store, secrets.ScopeUser, "google:alice", "CODEX_AUTH_JSON", value); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() string {
		row, err := secrets.GetSecret(db.Store, secrets.ScopeUser, "google:alice", "CODEX_AUTH_JSON")
		if errors.Is(err, secrets.ErrSecretNotFound) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return row.Value
	}
	runner := &loginRunner{out: runedv1.RunOutcome{Outcome: runedv1.OutcomeOK, Logins: map[string]string{"CODEX_AUTH_JSON": "refreshed"}}}
	loop := NewLoop(db, runner, LoopConfig{})
	loop.StopQueue()
	run := func(sender string) {
		t.Helper()
		out, err := loop.dispatchRun(t.Context(), "demo", "", "telegram:user/42", "turn", sender, "hi", false, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if out.Logins != nil {
			t.Errorf("the credential left routd: %v", out.Logins)
		}
	}

	put("first")
	run("user:google:alice")
	if got := runner.req.Secrets["CODEX_AUTH_JSON"]; got != "first" {
		t.Errorf("a turn of the JWT subject carried %q", got)
	}
	put("first")
	run("telegram:user/42")
	if got := runner.req.Secrets["CODEX_AUTH_JSON"]; got != "first" {
		t.Errorf("turn carried %q, want the account's login", got)
	}
	if !slices.Contains(runner.req.EgressAllowlist, "chatgpt.com") {
		t.Errorf("allowlist %v lacks the login's host", runner.req.EgressAllowlist)
	}
	if got := stored(); got != "refreshed" {
		t.Errorf("stored = %q, want the refreshed login", got)
	}

	runner.during = func() {
		if err := acl.RemoveMembership(db.Store, "telegram:user/42", "google:alice"); err != nil {
			t.Fatal(err)
		}
	}
	put("before the unlink")
	run("telegram:user/42")
	if got := stored(); got != "refreshed" {
		t.Errorf("an unlink during the turn lost the refreshed login: %q", got)
	}
	if err := onboarding.Pair(db.Store, "telegram:user/42", "google:alice"); err != nil {
		t.Fatal(err)
	}

	runner.during = func() { put("signed in again") }
	run("telegram:user/42")
	if got := stored(); got != "signed in again" {
		t.Errorf("a turn overwrote a newer sign-in with %q", got)
	}

	runner.during = func() {
		_ = secrets.DeleteSecretRow(db.Store, secrets.ScopeUser, "google:alice", "CODEX_AUTH_JSON")
	}
	run("telegram:user/42")
	if got := stored(); got != "" {
		t.Errorf("a turn restored a login the user signed out of: %q", got)
	}

	put("alice")
	runner.during = nil
	run("telegram:user/7")
	if got := runner.req.Secrets["CODEX_AUTH_JSON"]; got != "" {
		t.Errorf("another sender's turn carried %q", got)
	}
}

func TestCmdLogin(t *testing.T) {
	db, loop, _ := recLoop(t)
	channel := &recChannel{}
	loop.channels = channel
	loop.webHost = "demo.example"
	ask := func(sender, text string) string {
		t.Helper()
		if !steerAs(loop, "telegram:group/7", "demo", sender, text) {
			t.Fatalf("%s not consumed", text)
		}
		return lastAck(t, channel)
	}
	if err := addMembership(db, "google:alice", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	if err := addMembership(db, "telegram:user/9", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	if err := onboarding.Pair(db.Store, "telegram:user/42", "google:alice"); err != nil {
		t.Fatal(err)
	}
	const page = "https://demo.example/dash/me/logins/"

	if got := ask("telegram:user/7", "/login codex"); strings.Contains(got, page) || !strings.Contains(got, "operator") {
		t.Errorf("a normal user got %q", got)
	}
	for _, login := range secrets.Logins {
		if got := ask("telegram:user/42", "/login "+login.Service); !strings.HasSuffix(got, page+login.Service) {
			t.Errorf("/login %s = %q", login.Service, got)
		}
	}
	if got := ask("telegram:user/42", "/login"); got != "Usage: /login claude|codex|agy" {
		t.Errorf("/login = %q", got)
	}
	if got := ask("telegram:user/9", "/login agy"); !strings.Contains(got, page+"agy") || !strings.Contains(got, "/link") {
		t.Errorf("an operator without a linked account got %q", got)
	}
}
