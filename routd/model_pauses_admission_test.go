package routd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/folders"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

type admissionDeleteStore struct {
	objstore.Store
	fired bool
}

func (s *admissionDeleteStore) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if !s.fired && w.Entity == schema.TurnContexts && w.Op == objstore.Put {
			s.fired = true
			if _, _, err := folders.DeleteGroup(store.NewOver(s.Store), "a"); err != nil {
				return false, err
			}
			break
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

type admissionProvider struct {
	srv  *Server
	runs []runedv1.RunRequest
}

func (p *admissionProvider) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	p.runs = append(p.runs, req)
	tc, _ := turns.TurnContextOf(p.srv.db.Store, req.TurnID)
	fns := p.srv.buildRoutdFns(turnMCP{folder: tc.Folder, turnID: tc.TurnID, attempt: tc.AttemptID})
	result := ipc.TurnResult{TurnID: req.TurnID, Status: "error", ProviderFailure: &apiv1.ProviderFailure{Reason: "outage"}}
	_, err := fns.SubmitTurn(tc.Folder, result)
	return runedv1.RunOutcome{RunID: "admission-run", Outcome: runedv1.OutcomeError}, err
}

// A deletion between routing and admission must not restore the deleted input.
func TestAdmissionCannotRestoreDeletedInput(t *testing.T) {
	db, l, fixture, _ := pauseFixture(t)
	p := &admissionProvider{srv: fixture.srv}
	l.runner = p
	jid := "telegram:group/admission"
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + jid, Target: "a"}})
	pauseInput(t, db, jid, "private", "sender", "private prior tenant input", time.Now())
	gate := &admissionDeleteStore{Store: db.Obj()}
	db.setRaw(gate)
	if err := l.processGroupMessages(jid); !errors.Is(err, turns.ErrGroupMissing) {
		t.Fatalf("admission: %v", err)
	}
	tc, ok := turns.TurnContextOf(db.Store, "private")
	if !gate.fired || db.GroupExists("a") || ok {
		t.Fatalf("late admission state: %+v exists=%v", tc, ok)
	}
	if routes, err := routes.RouteTable(db.Store); err != nil || len(routes) != 0 {
		t.Fatalf("routes after deletion: %+v err=%v", routes, err)
	}
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "a"}); err != nil {
		t.Fatal(err)
	}
	processPauseChat(t, l, jid)
	for _, run := range p.runs {
		if strings.Contains(run.MessageBatch, "private prior tenant input") {
			t.Fatalf("deleted input dispatched: %+v", run)
		}
	}
}
