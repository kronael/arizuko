package routd

// BUGS F63: a denied container capability left no signal anywhere. web:publish
// resolving false makes container/runner skip both web bind mounts, so the
// agent simply finds no ~/public_html — indistinguishable from a broken mount,
// and diagnosed as one (wrongly, four times) because the host had nothing to
// grep. dispatchRun now logs every capability decision at the point it makes
// them; these tests assert the line exists AND tracks the real decision.

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
)

// captureInfoLog redirects the default slog to a buffer for the test's duration.
func captureInfoLog(t *testing.T) func() string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf.String
}

// dispatchOnce drives one turn through the loop and returns the RunRequest
// runed would have received.
func dispatchOnce(t *testing.T, db *DB) runedv1.RunRequest {
	t.Helper()
	var got runedv1.RunRequest
	runner := runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		got = req
		_, _ = db.RecordTurnResult(string(req.Folder), req.TurnID, "s1", "success", "", store.TurnUsage{})
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	})
	loop := NewLoop(db, runner, LoopConfig{})
	loop.StopQueue()
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "slack:T/C/U", Sender: "u1",
		Content: "hi", Timestamp: time.Now().UTC(), Verb: "message"})
	if err := loop.processGroupMessages("slack:T/C/U"); err != nil {
		t.Fatalf("process: %v", err)
	}
	return got
}

// TestDispatchLogsDeniedWebPublish is F63 itself: the folder holds no
// web:publish grant, the web surface is silently absent, and the ONLY
// attribution an operator can get is this line.
func TestDispatchLogsDeniedWebPublish(t *testing.T) {
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_ = db.PutGroupRow(core.Group{Folder: "demo"})

	logged := captureInfoLog(t)
	req := dispatchOnce(t, db)

	if req.WebPublish {
		t.Fatal("ungranted folder got WebPublish (test premise broken)")
	}
	out := logged()
	if !strings.Contains(out, "web_publish=false") {
		t.Errorf("denial not logged; an absent ~/public_html stays unattributable.\nlog: %s", out)
	}
	// The folder must be named, or the line cannot be traced to a grant.
	if !strings.Contains(out, "folder=demo") {
		t.Errorf("capability log does not name the folder.\nlog: %s", out)
	}
	// The other decisions ride the same line (BUGS F63).
	for _, want := range []string{"egress=false", "gh_write=false"} {
		if !strings.Contains(out, want) {
			t.Errorf("capability log missing %q.\nlog: %s", want, out)
		}
	}
}

// TestDispatchLogsGrantedWebPublish pins the line to the DECISION rather than a
// constant: granting web:publish must flip both the RunRequest and the log.
func TestDispatchLogsGrantedWebPublish(t *testing.T) {
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_ = db.PutGroupRow(core.Group{Folder: "demo"})

	if err := grantACL(db, core.ACLRow{Principal: "folder:demo", Scope: "demo", Action: "web:publish", GrantedBy: "test"}); err != nil {
		t.Fatalf("grant: %v", err)
	}

	logged := captureInfoLog(t)
	req := dispatchOnce(t, db)

	if !req.WebPublish {
		t.Fatal("granted folder did not get WebPublish (test premise broken)")
	}
	if out := logged(); !strings.Contains(out, "web_publish=true") {
		t.Errorf("capability log did not follow the grant.\nlog: %s", out)
	}
}

// TestDispatchCapabilitiesNeedTheirOwnRow is BUGS L538: the container
// capabilities describe the sandbox, so only a row naming one grants it. A folder
// holding `admin`, `mcp:*` or `*` gets none of them; an explicit row grants one;
// a deny naming it wins over the allow.
func TestDispatchCapabilitiesNeedTheirOwnRow(t *testing.T) {
	for _, c := range []struct {
		name string
		rows []core.ACLRow
		want [3]bool
	}{
		{"admin", []core.ACLRow{{Action: "admin", Scope: "demo"}}, [3]bool{}},
		{"mcp:*", []core.ACLRow{{Action: "mcp:*", Scope: "demo"}}, [3]bool{}},
		{"*", []core.ACLRow{{Action: "*", Scope: "**"}}, [3]bool{}},
		{"explicit", []core.ACLRow{
			{Action: "egress", Scope: "demo"},
			{Action: "web:publish", Scope: "demo"},
			{Action: "gh:write", Scope: "demo"},
		}, [3]bool{true, true, true}},
		{"deny wins", []core.ACLRow{
			{Action: "egress", Scope: "demo"},
			{Action: "egress", Scope: "**", Effect: store.EffectDeny},
			{Action: "gh:write", Scope: "demo"},
		}, [3]bool{false, false, true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, err := OpenMem()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			_ = db.PutGroupRow(core.Group{Folder: "demo"})
			for _, row := range c.rows {
				row.Principal, row.GrantedBy = "folder:demo", "test"
				if err := grantACL(db, row); err != nil {
					t.Fatalf("grant %+v: %v", row, err)
				}
			}
			req := dispatchOnce(t, db)
			if got := [3]bool{req.Egress, req.WebPublish, req.GHWrite}; got != c.want {
				t.Errorf("egress, web:publish, gh:write = %v, want %v", got, c.want)
			}
		})
	}
}
