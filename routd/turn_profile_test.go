package routd

import (
	"context"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
)

// profileStore records every store call of a phase: reads per entity, and per
// batch the entities it writes.
type profileStore struct {
	objstore.Store
	reads   map[string]int
	batches []string
	callers map[string]int
	// counts holds the reads and the batches of each phase's latest run.
	counts map[string][2]int
}

func callerChain() string {
	pcs := make([]uintptr, 40)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var chain []string
	for {
		f, more := frames.Next()
		name := f.Function
		if strings.Contains(name, "arizuko/") && !strings.Contains(name, "objstore") &&
			!strings.Contains(name, "_test") && !strings.Contains(name, "profile") {
			name = name[strings.LastIndex(name, "/")+1:]
			chain = append(chain, name)
		}
		if !more || len(chain) >= 5 {
			break
		}
	}
	return strings.Join(chain, " < ")
}

func (p *profileStore) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if p.callers != nil {
		p.callers[q.Entity+" ← "+callerChain()]++
	}
	p.reads[q.Entity]++
	return p.Store.Query(ctx, q)
}

func (p *profileStore) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	entities := map[string]int{}
	for _, w := range writes {
		entities[w.Entity]++
	}
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(entities)) {
		parts = append(parts, fmt.Sprintf("%s×%d", name, entities[name]))
	}
	ok, err := p.Store.GuardedBatch(ctx, checks, writes)
	p.batches = append(p.batches, fmt.Sprintf("%d writes ok=%v [%s]", len(writes), ok, strings.Join(parts, " ")))
	return ok, err
}

func (p *profileStore) phase(t *testing.T, name string) {
	t.Helper()
	total := 0
	var parts []string
	for _, entity := range slices.Sorted(maps.Keys(p.reads)) {
		total += p.reads[entity]
		parts = append(parts, fmt.Sprintf("%s×%d", entity, p.reads[entity]))
	}
	t.Logf("%-8s %d reads [%s], %d batches", name, total, strings.Join(parts, " "), len(p.batches))
	for _, b := range p.batches {
		t.Logf("%-8s   batch: %s", name, b)
	}
	for _, c := range slices.Sorted(maps.Keys(p.callers)) {
		t.Logf("%-8s   read ×%d %s", name, p.callers[c], c)
	}
	p.counts[name] = [2]int{total, len(p.batches)}
	clear(p.callers)
	clear(p.reads)
	p.batches = nil
}

type profileRunner struct {
	t   *testing.T
	srv *Server
	p   *profileStore
}

func (r *profileRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	r.p.phase(r.t, "admit")
	r.srv.replyForTest(r.t, req.TurnID, "slack:T/C/U", "hello back")
	r.p.phase(r.t, "reply")
	if _, err := r.srv.recordTurnResult(req.TurnID, apiv1.TurnResult{TurnID: req.TurnID,
		SessionID: "sess", Status: "success"}); err != nil {
		r.t.Fatal(err)
	}
	r.p.phase(r.t, "result")
	return runedv1.RunOutcome{RunID: "run-1", Outcome: runedv1.OutcomeOK}, nil
}

// turnCallBounds is the most reads and batches each phase of the second turn
// of a chat may make. A change that lowers a count lowers its bound here.
var turnCallBounds = map[string][2]int{
	"ingest": {0, 1},
	"admit":  {70, 3},
	"reply":  {27, 4},
	"result": {12, 4},
	"finish": {21, 5},
}

// TestTurnStoreProfile reports the store calls of one addressed turn by phase
// and holds each phase to its bound, so a read that comes back is a failure
// and not a slower instance.
func TestTurnStoreProfile(t *testing.T) {
	base := memDB(t)
	p := &profileStore{Store: base.raw(), reads: map[string]int{}, callers: map[string]int{},
		counts: map[string][2]int{}}
	db := OpenOver(p)
	runner := &profileRunner{t: t, p: p}
	loop := NewLoop(db, runner, LoopConfig{})
	loop.StopQueue()
	srv := NewServer(db, loop, &fakeChannel{platformID: "p1"}, nil, DefaultEngagementTTL, "https://example.test")
	loop.BindServer(srv)
	runner.srv = srv
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
	const jid = "slack:T/C/U"
	for i, id := range []string{"m1", "m2"} {
		p.phase(t, "setup")
		rec := doJSON(t, srv.Handler(), "POST", "/v1/messages", "", apiv1.Message{ID: id,
			ChatJID: jid, Sender: "slack:user/u1", Content: "hi"})
		if rec.Code != 200 {
			t.Fatalf("ingest: %d %s", rec.Code, rec.Body.String())
		}
		t.Logf("—— turn %d ——", i+1)
		p.phase(t, "ingest")
		if err := loop.processGroupMessages(jid); err != nil {
			t.Fatal(err)
		}
		p.phase(t, "finish")
	}
	for _, name := range slices.Sorted(maps.Keys(turnCallBounds)) {
		got, bound := p.counts[name], turnCallBounds[name]
		if got[0] > bound[0] || got[1] > bound[1] {
			t.Errorf("%s made %d reads and %d batches, bound %d and %d", name, got[0], got[1], bound[0], bound[1])
		}
	}
}
