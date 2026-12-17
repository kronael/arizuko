package routd

// poll_load_test.go pins BUGS L821: routd reads a chat only when something
// wakes it. A 2 s poll over every chat saturated the shared store on hel1v5.

import (
	"context"
	"fmt"
	"github.com/kronael/arizuko/routd/turn"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

type countingStore struct {
	objstore.Store
	mu      sync.Mutex
	reads   map[string]int
	batches int
}

func TestWakeDrainsObservationBatches(t *testing.T) {
	for _, observations := range []int{200, 400} {
		t.Run(fmt.Sprint(observations), func(t *testing.T) {
			db := memDB(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			doSetRoutes(t, db, []core.Route{{Match: "at=agent", Target: "demo"}, {Match: "platform=slack", Target: "demo?observe"}})
			jid := "slack:T/C"
			now := time.Now().UTC()
			var last core.Message
			for i := 0; i <= observations; i++ {
				content := "observation"
				if i == observations {
					content = "@agent answer"
				}
				msg := core.Message{ID: fmt.Sprintf("m%03d", i), ChatJID: jid, Sender: "u", Content: content, Timestamp: now.Add(time.Duration(i) * time.Millisecond)}
				last = msg
				if err := db.PutMessage(msg); err != nil {
					t.Fatal(err)
				}
			}
			runner := &chanRunner{runs: make(chan string, 1)}
			loop := NewLoop(db, runner, LoopConfig{})
			defer loop.StopQueue()
			loop.q.EnqueueMessageCheck(jid)
			select {
			case got := <-runner.runs:
				if got != fmt.Sprintf("m%03d", observations) {
					t.Errorf("run = %s", got)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("mention did not run")
			}
			awaitCond(t, "queue did not finish", func() bool {
				return !loop.q.Group(jid).Active
			})
			if got := db.GetAgentCursor(jid); got != messages.MessageCursor(last) {
				t.Errorf("cursor = %q, want %q", got, messages.MessageCursor(last))
			}
		})
	}
}

func TestBatchContinuationAfterBusyOrSteer(t *testing.T) {
	for _, mode := range []string{"busy", "steer"} {
		t.Run(mode, func(t *testing.T) {
			db := memDB(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			jid := "web:demo"
			now := time.Now().UTC()
			var first, last core.Message
			for i := range pollBatch {
				msg := core.Message{ID: fmt.Sprintf("m%03d", i), ChatJID: jid, Sender: "u", Content: "question", Timestamp: now.Add(time.Duration(i) * time.Millisecond)}
				if i == 0 {
					if mode == "steer" {
						msg.Content = "/ping"
					}
					first = msg
				} else {
					msg.Topic = "other"
				}
				if err := db.PutMessage(msg); err != nil {
					t.Fatal(err)
				}
				last = msg
			}
			var calls atomic.Int32
			loop := NewLoop(db, runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
				if calls.Add(1) == 1 {
					return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
				}
				return runedv1.RunOutcome{Busy: true}, nil
			}), LoopConfig{})
			defer loop.StopQueue()
			loop.q.SetActive(jid, true)
			if err := loop.processGroupMessages(jid); err != nil {
				t.Fatal(err)
			}
			again := loop.q.Group(jid).Again
			wantCursor := messages.MessageCursor(first)
			if mode == "busy" {
				wantCursor = messages.MessageCursor(last)
			}
			if !again || db.GetAgentCursor(jid) != wantCursor {
				t.Fatalf("continuation=%t cursor=%q", again, db.GetAgentCursor(jid))
			}
			want := 2
			if mode == "steer" {
				want = 0
			}
			awaitCond(t, "the saved turns did not run", func() bool { return int(calls.Load()) == want })
		})
	}
}

func TestCommandWithPendingSuffixContinues(t *testing.T) {
	for name, messages := range map[string][]string{
		"command first": {"/ping", "answer me"},
		"older prefix":  {"older question", "/ping", "answer me"},
	} {
		t.Run(name, func(t *testing.T) {
			db := memDB(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			jid := "web:demo"
			now := time.Now()
			for i, content := range messages {
				msg := core.Message{ID: fmt.Sprint(i), ChatJID: jid, Sender: "u", Content: content,
					Timestamp: now.Add(time.Duration(i) * time.Second)}
				if err := db.PutMessage(msg); err != nil {
					t.Fatal(err)
				}
			}
			loop := NewLoop(db, nopRunner{}, LoopConfig{})
			defer loop.StopQueue()
			loop.q.SetActive(jid, true)
			if err := loop.processGroupMessages(jid); err != nil {
				t.Fatal(err)
			}
			again := loop.q.Group(jid).Again
			if !again {
				t.Fatal("command suffix was not queued")
			}
		})
	}
}

func (c *countingStore) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	c.mu.Lock()
	c.reads[q.Entity]++
	if q.Key.Op == objstore.AnyKey {
		c.reads[q.Entity+" whole"]++
	}
	c.mu.Unlock()
	return c.Store.Query(ctx, q)
}

func (c *countingStore) count(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads[key]
}

func (c *countingStore) total() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.totalLocked()
}

func (c *countingStore) totalLocked() int {
	n := 0
	for k, v := range c.reads {
		if !strings.HasSuffix(k, " whole") {
			n += v
		}
	}
	return n
}

// countedLoop is a loop over a store that counts every read, the queue stopped.
func countedLoop(t *testing.T) (*DB, *Loop, *countingStore) {
	t.Helper()
	base := memDB(t)
	counter := &countingStore{Store: base.raw(), reads: map[string]int{}}
	db := OpenOver(counter)
	l := NewLoop(db, nopRunner{}, LoopConfig{})
	l.StopQueue()
	return db, l, counter
}

// A wake reads no turn: gitd re-delivers its held CI events one wake each, and
// a turn_context read per wake grew with every turn ever run (BUGS L823).
func TestWakeReadsNoTurn(t *testing.T) {
	db, l, counter := countedLoop(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "eng"})
	doSetRoutes(t, db, []core.Route{{Match: "platform=github", Target: "eng?observe"}})
	srv := NewServer(db, l, nil, nil, 0, "")
	clear(counter.reads)
	const jid = "github:o/r"
	if _, err := srv.ingestMessage(apiv1.Message{ID: "gh-1", ChatJID: jid,
		Sender: "github:ci", Content: "[github kind=check_run] tests passed",
		Topic: "pr/1"}, "", ""); err != nil {
		t.Fatal(err)
	}
	ingest := counter.total()
	if err := l.processGroupMessages(jid); err != nil {
		t.Fatal(err)
	}
	t.Logf("store reads: ingest %d, wake %d, turn_context whole %d",
		ingest, counter.total()-ingest, counter.count(schema.TurnContexts+" whole"))
	if got := counter.count(schema.TurnContexts); got != 0 {
		t.Fatalf("turn_context reads per wake = %d, want 0", got)
	}
}

func (c *countingStore) chatReads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads[schema.Chats] + c.reads[schema.Messages]
}

// The loop sweeps the chats once at startup and then reads none of them, however
// many ticks pass: krons asked 471 queries per 2 s tick over 155 chats.
func TestTickReadsNoChat(t *testing.T) {
	base := memDB(t)
	counter := &countingStore{Store: base.raw(), reads: map[string]int{}}
	db := OpenOver(counter)
	const chatCount = 5
	for i := range chatCount {
		m := core.Message{ID: fmt.Sprintf("m%d", i), ChatJID: fmt.Sprintf("slack:T/C%d/U", i),
			Sender: "u", Content: "old", Timestamp: time.Now().UTC(), Verb: "message"}
		if err := db.PutMessage(m); err != nil {
			t.Fatal(err)
		}
		if err := chats.SetAgentCursor(db.Store, m.ChatJID, messages.MessageCursor(m)); err != nil {
			t.Fatal(err)
		}
	}
	l := NewLoop(db, nopRunner{}, LoopConfig{PollEvery: 5 * time.Millisecond})
	counter.mu.Lock()
	clear(counter.reads)
	counter.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	l.Run(ctx)

	// ChatJIDs once, then a cursor and a message read per chat.
	if got, startup := counter.chatReads(), 1+2*chatCount; got > startup {
		t.Fatalf("chat and message reads = %d over many ticks, want at most the startup sweep's %d", got, startup)
	}
}

// chanRunner reports each run on runs; with busyFirst, runed refuses the first.
type chanRunner struct {
	runs      chan string
	busyFirst bool
	n         atomic.Int32
}

func (r *chanRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	r.runs <- req.TurnID
	if r.n.Add(1) == 1 && r.busyFirst {
		return runedv1.RunOutcome{Busy: true}, nil
	}
	return runedv1.RunOutcome{RunID: "r", Outcome: runedv1.OutcomeOK}, nil
}

func TestBusyRefusalWakesDeferredTurn(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	runner := &chanRunner{runs: make(chan string, 4), busyFirst: true}
	l := NewLoop(db, runner, LoopConfig{})
	defer l.StopQueue()
	if err := db.PutMessage(core.Message{ID: "a", ChatJID: "web:demo", Sender: "u",
		Content: "q", Timestamp: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	l.Enqueue("web:demo")
	select {
	case <-runner.runs:
	case <-time.After(5 * time.Second):
		t.Fatal("first run never came")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		tc, ok := turns.TurnContextOf(db.Store, "a")
		if ok && tc.State == schema.TurnPendingRetry {
			l.q.SetClock(func() time.Time { return tc.NextAttemptAt })
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pending retry not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.q.Tick()
	select {
	case <-runner.runs:
	case <-time.After(5 * time.Second):
		t.Fatal("due pending retry did not wake")
	}
}

// An agent's inject_message or send to a group wakes the target chat itself.
func TestAgentMessageWakesTheChat(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	runner := &chanRunner{runs: make(chan string, 4)}
	l := NewLoop(db, runner, LoopConfig{})
	defer l.StopQueue()
	srv := NewServer(db, l, nil, nil, 0, "")
	if err := srv.putAgentMessage(turnMCP{}, core.Message{ID: "in-1", ChatJID: "web:demo",
		Sender: "u", Content: "q", Timestamp: time.Now().UTC(), Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runner.runs:
	case <-time.After(5 * time.Second):
		t.Fatal("the injected message never ran: nothing woke its chat")
	}
}

// gatedStore holds the owed-status read until the gate opens: a store too slow
// to answer it.
type gatedStore struct {
	objstore.Store
	gate chan struct{}
}

func (g *gatedStore) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.TurnContexts && slices.ContainsFunc(q.Where, func(c objstore.Cmp) bool { return c.Attr == "status_owed" }) {
		<-g.gate
	}
	return g.Store.Query(ctx, q)
}

// A restart dispatches the input written while routd was down however long the
// owed-status read takes: on krons the startup recovery held the chat sweep
// (BUGS L825).
func TestStartupSweepDoesNotWaitForOwedStatuses(t *testing.T) {
	base := memDB(t)
	_ = groups.PutGroupRow(base.Store, core.Group{Folder: "demo"})
	if err := base.PutMessage(core.Message{ID: "a", ChatJID: "web:demo", Sender: "u",
		Content: "q", Timestamp: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	gated := &gatedStore{Store: base.raw(), gate: make(chan struct{})}
	runner := &chanRunner{runs: make(chan string, 4)}
	l := NewLoop(OpenOver(gated), runner, LoopConfig{Channels: &recChannel{}})
	ctx, cancel := context.WithCancel(context.Background())
	go l.Run(ctx)
	defer func() {
		close(gated.gate)
		cancel()
		l.Wait(10 * time.Second)
	}()
	select {
	case <-runner.runs:
	case <-time.After(10 * time.Second):
		t.Fatal("the swept chat never ran: startup waited on the owed-status read")
	}
}

// A chat the open breaker refuses runs once the probe is due, with no new
// message to wake it: krons' CLI message waited behind a breaker that rhias/nemo
// opened, and nothing woke its chat again (BUGS L824).
func TestBreakerHeldWebTurnRunsWhenDue(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	now := time.Now().UTC()
	open := turns.TurnControlState{Phase: "open", Episode: "crash", NextProbeAt: now.Add(time.Hour)}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, open); err != nil || !ok {
		t.Fatalf("open the breaker: %v %v", ok, err)
	}
	runner := &chanRunner{runs: make(chan string, 4)}
	l := NewLoop(db, runner, LoopConfig{})
	defer l.StopQueue()
	var clock atomic.Int64
	clock.Store(now.UnixNano())
	l.q.SetClock(func() time.Time { return time.Unix(0, clock.Load()) })
	if err := db.PutMessage(core.Message{ID: "a", ChatJID: "web:demo", Sender: "u",
		Content: "q", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	// The web batch is a saved turn under its own work key; the breaker refuses
	// it and the key stays refused until the probe is due.
	key := turn.DeferredWorkPrefix + "a"
	held := func() {
		t.Helper()
		awaitCond(t, "the saved turn was not held", func() bool {
			s := l.q.Group(key)
			return s.Refused && !s.Active
		})
		select {
		case id := <-runner.runs:
			t.Fatalf("turn %s ran through an open breaker", id)
		default:
		}
	}
	held()
	logs := captureLogs(t)
	l.q.Tick()
	time.Sleep(200 * time.Millisecond)
	if n := strings.Count(logs.String(), "turn_id=a"); n != 0 {
		t.Fatalf("the tick replayed the held turn before the probe was due: %d lines", n)
	}
	held()
	clock.Store(open.NextProbeAt.Add(time.Second).UnixNano())
	probe := open
	probe.Phase, probe.ProbeTurnID, probe.ProbeAttemptID = "probe", "active-probe", "probe-attempt"
	if ok, err := turns.OpenTurnContext(db.Store, probe.ProbeTurnID, "demo", "", "web:probe", "u", "", &turns.TurnAdmission{AttemptID: probe.ProbeAttemptID}); err != nil || !ok {
		t.Fatalf("probe turn: %v %v", ok, err)
	}
	l.q.Reserve("web:probe", "demo", "", false, "")
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &open, probe); err != nil || !ok {
		t.Fatalf("start a probe: %v %v", ok, err)
	}
	l.q.Tick()
	select {
	case id := <-runner.runs:
		t.Fatalf("turn %s ran while another turn probes", id)
	case <-time.After(100 * time.Millisecond):
	}
	l.q.Release("web:probe")
	if err := turns.SetTurnState(db.Store, probe.ProbeTurnID, schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetRunReturned(db.Store, probe.ProbeTurnID, ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &probe, open); err != nil || !ok {
		t.Fatalf("reopen the breaker: %v %v", ok, err)
	}
	l.q.Tick()
	select {
	case <-runner.runs:
	case <-time.After(10 * time.Second):
		t.Fatal("the refused turn never ran once the probe was due")
	}
}

func TestBreakerRefusedChatRunsWhenDue(t *testing.T) {
	db := memDB(t)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	now := time.Now().UTC()
	open := turns.TurnControlState{Phase: "open", Episode: "crash", NextProbeAt: now.Add(time.Hour)}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, open); err != nil || !ok {
		t.Fatalf("open the breaker: %v %v", ok, err)
	}
	doSetRoutes(t, db, []core.Route{{Seq: 0, Match: "chat_jid=tg:1", Target: "demo"}})
	runner := &chanRunner{runs: make(chan string, 4)}
	l := NewLoop(db, runner, LoopConfig{})
	defer l.StopQueue()
	var clock atomic.Int64
	clock.Store(now.UnixNano())
	l.q.SetClock(func() time.Time { return time.Unix(0, clock.Load()) })
	if err := db.PutMessage(core.Message{ID: "a", ChatJID: "tg:1", Sender: "u",
		Content: "q", Timestamp: now, Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages("tg:1"); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-runner.runs:
		t.Fatalf("turn %s ran through an open breaker", id)
	default:
	}
	isWoken := func() bool {
		s := l.q.Group("tg:1")
		return s.Active || !s.Refused
	}
	l.q.Tick()
	if isWoken() {
		t.Fatal("the tick woke the chat before the probe was due")
	}
	clock.Store(open.NextProbeAt.Add(time.Second).UnixNano())
	probe := open
	probe.Phase, probe.ProbeTurnID, probe.ProbeAttemptID = "probe", "active-probe", "probe-attempt"
	if ok, err := turns.OpenTurnContext(db.Store, probe.ProbeTurnID, "demo", "", "web:probe", "u", "", &turns.TurnAdmission{AttemptID: probe.ProbeAttemptID}); err != nil || !ok {
		t.Fatalf("probe turn: %v %v", ok, err)
	}
	l.q.Reserve("web:probe", "demo", "", false, "")
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &open, probe); err != nil || !ok {
		t.Fatalf("start a probe: %v %v", ok, err)
	}
	l.q.Tick()
	if isWoken() {
		t.Fatal("the tick woke the chat while another turn probes")
	}
	l.q.Release("web:probe")
	if err := turns.SetTurnState(db.Store, probe.ProbeTurnID, schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetRunReturned(db.Store, probe.ProbeTurnID, ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, &probe, open); err != nil || !ok {
		t.Fatalf("reopen the breaker: %v %v", ok, err)
	}
	l.q.Tick()
	select {
	case <-runner.runs:
	case <-time.After(10 * time.Second):
		t.Fatal("the refused chat never ran once the probe was due")
	}
}

// partitionStore counts the message reads of each chat.
type partitionStore struct {
	objstore.Store
	mu    sync.Mutex
	chats map[string]int
}

func (p *partitionStore) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.Messages {
		p.mu.Lock()
		p.chats[q.Partition]++
		p.mu.Unlock()
	}
	return p.Store.Query(ctx, q)
}

// A dispatch, here the probe of a due breaker, reads no other chat: ordering
// model input and choosing the probe each read every chat's pending batch, 155
// on krons, per dispatch (BUGS L824, L827).
func TestDispatchReadsNoOtherChat(t *testing.T) {
	base := memDB(t)
	counter := &partitionStore{Store: base.raw(), chats: map[string]int{}}
	db := OpenOver(counter)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	now := time.Now().UTC()
	for i := range 5 {
		if err := db.PutMessage(core.Message{ID: fmt.Sprintf("o%d", i), ChatJID: fmt.Sprintf("web:other%d", i),
			Sender: "u", Content: "q", Timestamp: now}); err != nil {
			t.Fatal(err)
		}
		done := core.Message{ID: fmt.Sprintf("d%d", i), ChatJID: fmt.Sprintf("web:done%d", i),
			Sender: "u", Content: "q", Timestamp: now.Add(-time.Second)}
		if err := db.PutMessage(done); err != nil {
			t.Fatal(err)
		}
		if err := chats.SetAgentCursor(db.Store, done.ChatJID, messages.MessageCursor(done)); err != nil {
			t.Fatal(err)
		}
	}
	open := turns.TurnControlState{Phase: "open", Episode: "crash", NextProbeAt: now.Add(-time.Second)}
	if ok, err := turns.WriteTurnControl(t.Context(), db.Store, nil, open); err != nil || !ok {
		t.Fatalf("open the breaker: %v %v", ok, err)
	}
	if err := db.PutMessage(core.Message{ID: "a", ChatJID: "web:demo", Sender: "u",
		Content: "q", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	runner := &chanRunner{runs: make(chan string, 4)}
	l := NewLoop(db, runner, LoopConfig{})
	defer l.StopQueue()
	counter.mu.Lock()
	clear(counter.chats)
	counter.mu.Unlock()
	if err := l.processGroupMessages("web:demo"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runner.runs:
	case <-time.After(10 * time.Second):
		t.Fatal("the due probe did not run")
	}
	counter.mu.Lock()
	defer counter.mu.Unlock()
	for jid, n := range counter.chats {
		if jid != "web:demo" {
			t.Fatalf("the dispatch read chat %s %d times: %v", jid, n, counter.chats)
		}
	}
}

// A batch held behind its folder's older retry marks its chat for the tick to
// wake: nothing else re-enqueues it once the retry has run (BUGS L824).
func TestHeldModelInputMarksTheChatRefused(t *testing.T) {
	db, l, runner, tc, now := deferredFixture(t)
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=telegram:group/9", Target: "demo"}})
	if err := db.PutMessage(core.Message{ID: "newer", ChatJID: "telegram:group/9", Sender: "u",
		Content: "q", Timestamp: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err := l.processGroupMessages("telegram:group/9"); err != nil {
		t.Fatal(err)
	}
	refused := l.q.Group("telegram:group/9").Refused
	if len(runner.runs) != 0 || !refused {
		t.Fatalf("held behind retry %s: runs=%d refused=%v, want no run and a refused chat",
			tc.TurnID, len(runner.runs), refused)
	}
}

// scanStore counts the rows each read examines: a filter runs after the key
// selects, so a filtered read costs every row of its key range.
type scanStore struct {
	objstore.Store
	mu      sync.Mutex
	scanned map[string]int
}

func (c *scanStore) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	whole := q
	whole.Where, whole.Limit, whole.Project = nil, 0, nil
	all, err := c.Store.Query(ctx, whole)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.scanned[q.Entity] += len(all)
	c.mu.Unlock()
	return c.Store.Query(ctx, q)
}

// The 30 s pass and a run's end examine the live turns only: a finished turn
// has moved to turn_archive, which neither reads (BUGS L823: 5,693 rows on
// krons, read whole four times a pass).
func TestPassAndRunEndExamineOnlyLiveTurns(t *testing.T) {
	base := memDB(t)
	if err := groups.PutGroupRow(base.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	const finished = 40
	for i := range finished {
		id := fmt.Sprintf("done-%d", i)
		if _, err := turns.OpenTurnContext(base.Store, id, "demo", "", "web:demo", "u", "", nil); err != nil {
			t.Fatal(err)
		}
		if err := turns.SetRunReturned(base.Store, id, ""); err != nil {
			t.Fatal(err)
		}
		if err := turns.SetTurnState(base.Store, id, schema.TurnDone); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := turns.OpenTurnContext(base.Store, "live", "demo", "", "web:demo", "u", "", nil); err != nil {
		t.Fatal(err)
	}
	counter := &scanStore{Store: base.raw(), scanned: map[string]int{}}
	db := OpenOver(counter)
	l := NewLoop(db, nopRunner{}, LoopConfig{})
	l.StopQueue()
	if err := l.q.Recover(false); err != nil {
		t.Fatal(err)
	}
	l.q.Tick()
	l.q.RecoverStatuses()
	t.Logf("rows examined: %v", counter.scanned)
	if got := counter.scanned[schema.TurnArchive]; got != 0 {
		t.Errorf("turn_archive rows examined = %d, want 0", got)
	}
	if got := counter.scanned[schema.TurnContexts]; got > 3 {
		t.Errorf("turn_context rows examined = %d, want at most 3: one live turn, three reads", got)
	}
}

func TestRuntimeRecoveryReadsTheLivePartitionOnce(t *testing.T) {
	db, l, c := countedLoop(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "eng"}); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		if _, err := turns.OpenTurnContext(db.Store, fmt.Sprint(i), "eng", "", "chat", "u", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	clear(c.reads)
	if err := l.q.Recover(false); err != nil {
		t.Fatal(err)
	}
	if n := c.count(schema.TurnContexts); n != 1 {
		t.Fatalf("runtime recovery made %d turn_context reads, want one", n)
	}
}
