package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/tasks"
)

// TestGroupCreatePage_CommitsTheAdminGrantWithTheFolder is BUGS L247 stated as
// an assertion. POST /dash/groups/new writes the group row, the member edge,
// the creator's admin grant and the audit row in ONE transaction, and
// objstore/README.md names that shape
// security-bearing: the escalation it prevents is a folder whose creator holds
// no admin on it, or holds one the audit does not record.
//
// It drives the HANDLER, not CreateGroupWithAdmin. A fixture that called the
// store method would prove the method and leave the page — the part that
// resolves the caller and decides the admin principal — untested, which is the
// hole the entry names.
func TestGroupCreatePage_CommitsTheAdminGrantWithTheFolder(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)

	mux := newMux(d)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/groups/new", "folder=team2", "alice@x"))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST create = %d body=%q, want 303", w.Code, w.Body.String())
	}
	if got := len(tasks.ListTasks(store.NewOver(routd), "team2", false)); got != 5 {
		t.Errorf("%d default tasks, want 5", got)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "groups", "team2", ".git")); err != nil {
		t.Errorf("the group dir is not a git repository: %v", err)
	}

	if !hasFolder(t, routd, "team2") {
		t.Fatal("the group row is missing, so the folder was never created")
	}
	// The grant is read back as a ROW. auth.Authorize alone cannot see it here:
	// the creator already holds `**`, so the evaluator answers yes whether or
	// not this transaction wrote anything — a mutation that scoped the grant to
	// the wrong folder passed an Authorize-only assertion.
	rows, err := acl.ListACL(store.NewOver(routd), "alice@x")
	if err != nil {
		t.Fatalf("read back the creator's grants: %v", err)
	}
	found := false
	for _, row := range rows {
		if row.Action == "admin" && row.Scope == "team2/**" && row.Effect == "allow" {
			found = true
		}
	}
	if !found {
		t.Errorf("no `admin` grant on team2/** for the creator; got %+v", rows)
	}
	// And the evaluator honours it, on the folder AND on a child of it. A bare
	// `team2` scope reads as admin of the folder and 403 on every child, because
	// matchSegments ends on len(in) == 0 (BUGS L206).
	creator := auth.Caller{Principal: "alice@x"}
	if !auth.Authorize(store.NewOver(routd), creator, "admin", "team2", nil) {
		t.Error("the creator holds no admin on the folder they just created")
	}
	if !auth.Authorize(store.NewOver(routd), creator, "admin", "team2/sre", nil) {
		t.Error("the creator holds no admin on a CHILD of the folder they just created")
	}
	if got := auditActor(t, d, "group.create"); got != "alice@x" {
		t.Errorf("group.create actor_sub = %q, want alice@x", got)
	}
}

// A folder the caller may not administer is refused BEFORE anything is written.
// requireAdmin runs after the folder syntax checks, so a partial write here
// would leave a group nobody was allowed to make.
func TestGroupCreatePage_RefusesAFolderTheCallerCannotAdminister(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	t.Setenv("DATA_DIR", t.TempDir())
	seedAdmin(t, routd, "bob@x", "bobland")

	mux := newMux(d)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/groups/new", "folder=elsewhere", "bob@x"))
	if w.Code == http.StatusSeeOther {
		t.Fatalf("create succeeded for a folder bob may not administer")
	}
	if hasFolder(t, routd, "elsewhere") {
		t.Error("the refusal still wrote the group row")
	}
}

// A folder that already exists is refused with 409 and keeps its row and tasks.
func TestGroupCreatePage_AnExistingFolderIsAConflict(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	t.Setenv("DATA_DIR", t.TempDir())
	mux := newMux(d)
	for _, want := range []int{http.StatusSeeOther, http.StatusConflict} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, adminReq("POST", "/dash/groups/new", "folder=team3", "alice@x"))
		if w.Code != want {
			t.Fatalf("POST create = %d body=%q, want %d", w.Code, w.Body.String(), want)
		}
	}
	if got := len(tasks.ListTasks(store.NewOver(routd), "team3", false)); got != 5 {
		t.Errorf("%d default tasks, want 5", got)
	}
}

// The group is committed when its directory setup fails. The answer says so,
// and creating the same folder again finishes the setup.
func TestGroupCreatePage_ASetupFailureSaysTheGroupExists(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	dataDir := t.TempDir()
	t.Setenv("DATA_DIR", dataDir)
	block := filepath.Join(dataDir, "web", "pub")
	if err := os.MkdirAll(filepath.Dir(block), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(block, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mux := newMux(d)

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/groups/new", "folder=team4", "alice@x"))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "group exists") {
		t.Fatalf("POST create = %d %q, want 500 saying the group exists", w.Code, w.Body.String())
	}
	if !hasFolder(t, routd, "team4") {
		t.Fatal("the committed group is gone")
	}

	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, adminReq("POST", "/dash/groups/new", "folder=team4", "alice@x"))
	if w.Code != http.StatusConflict {
		t.Fatalf("retry = %d %q, want 409", w.Code, w.Body.String())
	}
	for _, p := range []string{
		filepath.Join(dataDir, "web", "pub", "team4"),
		filepath.Join(dataDir, "groups", "team4", ".git"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("the retry left %s missing: %v", p, err)
		}
	}
}

// A new world whose own host does not open says so, and is created all the same.
func TestGroupCreatePageNamesAHostThatDoesNotOpen(t *testing.T) {
	d, routd := splitAdminDash(t, "alice@x")
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("HOSTING_DOMAIN", "invalid")
	w := httptest.NewRecorder()
	newMux(d).ServeHTTP(w, adminReq("POST", "/dash/groups/new", "folder=acme", "alice@x"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "acme.invalid") || !strings.Contains(w.Body.String(), "/pub/acme/") {
		t.Fatalf("POST create = %d %s, want the host named and the /pub path", w.Code, w.Body.String())
	}
	if !hasFolder(t, routd, "acme") {
		t.Fatal("the world was not created")
	}
}
