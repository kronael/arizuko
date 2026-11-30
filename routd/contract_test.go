package routd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
)

// stubRunner records the POST /v1/runs body and, on Run, replies through
// routd's append-and-deliver (the sole appender) then returns
// {outcome:ok, session_id:stub}. Mirrors the stub runed of routd/README.md
// §"Code pointers", the standalone-readiness bar.
type stubRunner struct {
	t        *testing.T
	srv      *Server
	gotBatch string
	gotTurn  string
	busy     bool // when set, reject the run as busy (runed at capacity)
}

func (r *stubRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	r.gotBatch = req.MessageBatch
	r.gotTurn = req.TurnID
	if r.busy {
		// runed did not admit (folder busy / at cap): a retryable reject, no
		// callback, no submit_turn.
		return runedv1.RunOutcome{Busy: true}, nil
	}
	// the agent's reply lands through routd's append-and-deliver (the sole
	// appender).
	r.srv.replyForTest(r.t, req.TurnID, req.ChatJID, "hello back")
	// the agent submits its turn.
	first, _ := r.srv.db.RecordTurnResult(string(req.Folder), req.TurnID, "sess-stub", "success", "", store.TurnUsage{})
	if first {
		_ = r.srv.db.SetTurnState(req.TurnID, "done")
	}
	return runedv1.RunOutcome{RunID: "run-stub", Outcome: runedv1.OutcomeOK}, nil
}

func newTestRoutd(t *testing.T) (*DB, *Server, *stubRunner) {
	t.Helper()
	db, err := OpenMem()
	if err != nil {
		t.Fatalf("open mem db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	runner := &stubRunner{t: t}
	loop := NewLoop(db, runner, LoopConfig{})
	loop.StopQueue() // drive processGroupMessages directly; no async dispatch races
	srv := NewServer(db, loop, nil, nil, DefaultEngagementTTL, "https://example.test")
	runner.srv = srv
	return db, srv, runner
}

// TestContractRoundTrip is the standalone-readiness bar of routd/README.md
// §"Code pointers": ingest → route → loop dispatches a stub run → callback
// reply appends one bot row → submit_turn recorded in turn_results, duplicate
// dropped.
func TestContractRoundTrip(t *testing.T) {
	db, srv, runner := newTestRoutd(t)
	h := srv.Handler()

	// register the target group and a single route rule.
	if err := db.PutGroup(core.Group{Folder: "demo"}); err != nil {
		t.Fatalf("put group: %v", err)
	}
	doJSON(t, h, "PUT", "/v1/routes", "", map[string]any{"routes": []apiv1.Route{{Seq: 0, Match: "platform=slack", Target: "demo"}}})

	// (1) ingest an inbound via POST /v1/messages. The adapter sends a stable
	// platform id and no X-Idempotency-Key (the id is the dedup key).
	in := apiv1.Message{ID: "m1", ChatJID: "slack:T/C/U", Sender: "u1", Content: "hi", Verb: "message"}
	rec := doJSON(t, h, "POST", "/v1/messages", "", in)
	if rec.Code != 200 {
		t.Fatalf("ingest status=%d body=%s", rec.Code, rec.Body.String())
	}
	appendAccepted(t, srv, "slack:T/C/U")
	if !messageExists(db, "slack:T/C/U", "m1") {
		t.Fatal("inbound row not stored")
	}

	// (2) the loop resolves the route and dispatches.
	hadOutput, err := srv.loop.processGroupMessages("slack:T/C/U")
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if !hadOutput {
		t.Fatal("expected the run to report output")
	}

	// (3) runed was called with the rendered batch + turn_id.
	if runner.gotTurn != "m1" {
		t.Fatalf("runed turn_id=%q want m1", runner.gotTurn)
	}
	if !strings.Contains(runner.gotBatch, "hi") {
		t.Fatalf("rendered batch missing trigger content: %q", runner.gotBatch)
	}

	// (4) the callback reply appended exactly one bot row.
	bots := countBots(t, db, "slack:T/C/U")
	if bots != 1 {
		t.Fatalf("bot rows=%d want 1", bots)
	}

	// (5) turn_results has one row; a duplicate submit_turn is dropped.
	first, _ := db.RecordTurnResult("demo", "m1", "sess-stub", "success", "", store.TurnUsage{})
	if first {
		t.Fatal("duplicate submit_turn was recorded (want dropped)")
	}
}

// TestTurnReplyAppendsAndDelivers checks the sole appender writes the bot row
// and delivers via the Deliverer, stamping the platform id on the row.
func TestTurnReplyAppendsAndDelivers(t *testing.T) {
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dl := &fakeDeliverer{platformID: "1716.0042"}
	srv := NewServer(db, nil, dl, nil, 0, "")
	if err := db.store().PutGroup(core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	db.PutTurnContext("t1", "demo", "", "slack:T/C/U", "u1", "")

	srv.replyForTest(t, "t1", "slack:T/C/U", "answer")
	if dl.sends != 1 {
		t.Fatalf("deliverer sends=%d want 1", dl.sends)
	}
	if countBots(t, db, "slack:T/C/U") != 1 {
		t.Fatal("want exactly one bot row")
	}
	row := turnBotRow(t, db, "slack:T/C/U", "t1")
	if st := statusOf(t, db, row.ID); st != core.MessageStatusSent || row.PlatformID != "1716.0042" {
		t.Fatalf("bot row = (%q, %q), want (sent, 1716.0042)", st, row.PlatformID)
	}
}

// TestResultRecordsOutcome checks recordTurnResult (submit_turn) records
// session_id, cost, flips turn state, and dedups on (folder, turn_id).
func TestResultRecordsOutcome(t *testing.T) {
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := NewServer(db, nil, nil, nil, 0, "")
	if err := db.store().PutGroup(core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	db.PutTurnContext("t9", "demo", "main", "web:demo", "u1", "")

	body := apiv1.TurnResult{TurnID: "t9", SessionID: "sX", Status: "success",
		Models: map[string]apiv1.ModelUsage{"claude": {Input: 100, Output: 20, CostCents: 3}}}
	first, err := srv.recordTurnResult("t9", body)
	if err != nil || !first.OK {
		t.Fatalf("first result: recorded=%v err=%v", first, err)
	}
	if got := db.SessionID("demo", "main"); got != "sX" {
		t.Fatalf("session not persisted: %q", got)
	}
	// duplicate → recorded:false.
	if again, err := srv.recordTurnResult("t9", body); err != nil || !again.OK {
		t.Fatalf("duplicate result: recorded=%v err=%v (want dropped)", again, err)
	}
}

// TestRouteTokenRoundTrip checks a REST-minted token resolves. Resolution is
// deliberately NOT an HTTP leg: webd and proxyd are FS-mounted on routd.db and
// call store.LookupRouteToken in-process, so that is what the round trip
// exercises (ROUTING.md).
func TestRouteTokenRoundTrip(t *testing.T) {
	db, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_ = db.PutGroup(core.Group{Folder: "acme"})
	srv := NewServer(db, nil, nil, nil, 0, "https://x.test")
	h := srv.Handler()

	rec := doJSON(t, h, "POST", "/v1/route_tokens/chat", "",
		apiv1.RouteTokenRequest{OwnerFolder: "acme", TargetFolder: "acme"})
	if rec.Code != 201 {
		t.Fatalf("issue status=%d body=%s", rec.Code, rec.Body.String())
	}
	// Unified fold shape (resreg/README.md): {token,jid,url}, not the retired RouteTokenResponse.
	var issued struct {
		Token string `json:"token"`
		JID   string `json:"jid"`
	}
	json.Unmarshal(rec.Body.Bytes(), &issued)
	if issued.Token == "" || issued.JID != "web:acme" {
		t.Fatalf("issued=%+v", issued)
	}

	row, ok := resolveToken(db, issued.Token)
	if !ok || row.JID != "web:acme" || row.OwnerFolder != "acme" {
		t.Fatalf("resolve: jid=%q owner=%q ok=%v", row.JID, row.OwnerFolder, ok)
	}
}

// --- helpers ---

type fakeDeliverer struct {
	platformID string
	sends      int
	docErr     error
	// sendErr makes Send fail, which is the pending path: the row is stored as
	// it stands and the outbound sweep re-sends it later.
	sendErr error
}

func (d *fakeDeliverer) Send(_, _, _, _, _, _ string, _ string) (string, error) {
	d.sends++
	if d.sendErr != nil {
		return "", d.sendErr
	}
	return d.platformID, nil
}
func (d *fakeDeliverer) SendVia(_, _, _ string) (string, error) {
	d.sends++
	return d.platformID, nil
}
func (d *fakeDeliverer) SendOptions(_, _ string, _ []chanlib.Option, _, _ string) (string, error) {
	d.sends++
	return d.platformID, nil
}
func (d *fakeDeliverer) React(_, _, _ string) error       { return nil }
func (d *fakeDeliverer) Edit(_, _, _, _ string) error     { return nil }
func (d *fakeDeliverer) HasCapability(_, _ string) bool   { return false }
func (d *fakeDeliverer) Delete(_, _, _ string) error      { return nil }
func (d *fakeDeliverer) Pin(_, _ string) error            { return nil }
func (d *fakeDeliverer) Unpin(_, _ string, _ bool) error  { return nil }
func (d *fakeDeliverer) Typing(_, _ string, _ bool) error { return nil }
func (d *fakeDeliverer) Document(_, _, _, _, _, _, _, _ string, _ string) (string, error) {
	if d.docErr != nil {
		return "", d.docErr
	}
	return d.platformID, nil
}
func (d *fakeDeliverer) SendVoice(_, _, _, _, _ string, _ string) (string, error) {
	return d.platformID, nil
}

func (d *fakeDeliverer) Post(_, _ string, _ []string) (string, error)       { return d.platformID, nil }
func (d *fakeDeliverer) Forward(_, _, _ string) (string, error)             { return d.platformID, nil }
func (d *fakeDeliverer) Quote(_, _, _ string) (string, error)               { return d.platformID, nil }
func (d *fakeDeliverer) Repost(_, _ string) (string, error)                 { return d.platformID, nil }
func (d *fakeDeliverer) Dislike(_, _ string) error                          { return nil }
func (d *fakeDeliverer) SetSuggestions(_ string, _ []core.PanePrompt) error { return nil }
func (d *fakeDeliverer) SetName(_, _ string) error                          { return nil }
func (d *fakeDeliverer) RoundDone(_, _, _, _ string) error                  { return nil }
func (d *fakeDeliverer) FetchHistory(_ string, _ time.Time, _ int) ([]byte, error) {
	return nil, fmt.Errorf("no history")
}

// countBots counts one chat's bot rows — the agent's own output, read back
// through the chat partition that holds it.
func countBots(t *testing.T, db *DB, jid string) int {
	t.Helper()
	msgs, err := db.MessagesSince(jid, "")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range msgs {
		if m.BotMsg {
			n++
		}
	}
	return n
}

// appendAccepted runs the chat worker's append of the accepted rows. A wake
// does it on the chat's worker; these fixtures stop the queue.
func appendAccepted(t *testing.T, srv *Server, jid string) {
	t.Helper()
	if srv.loop == nil {
		appendAcceptedIn(t, srv.db, jid)
		return
	}
	if err := srv.loop.drainInbound(jid); err != nil {
		t.Fatalf("append the accepted rows of %s: %v", jid, err)
	}
}

// appendAcceptedIn is appendAccepted for a fixture that holds no loop.
func appendAcceptedIn(t *testing.T, db *DB, jid string) {
	t.Helper()
	l := NewLoop(db, nopRunner{}, LoopConfig{})
	l.StopQueue()
	if err := l.drainInbound(jid); err != nil {
		t.Fatalf("append the accepted rows of %s: %v", jid, err)
	}
}

func doJSON(t *testing.T, h http.Handler, method, path, idemKey string, body any) *httptest.ResponseRecorder {
	return doJSONKey(t, h, method, path, idemKey, body)
}

func doJSONKey(t *testing.T, h http.Handler, method, path, idemKey string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	if idemKey != "" {
		req.Header.Set("X-Idempotency-Key", idemKey)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_ = time.Now
	return rec
}

// Agent-to-agent delegation reaches the child as a `send`, and every
// agent-authored row is stamped BotMsg — so the child's chat holds only bot
// rows, the all-bot batch is dropped, and no container ever runs. The drop is
// silent by design, which is why that went unnoticed from August (BUGS L2).
// The CROSS-FOLDER case must say so.
func TestDispatch_ADelegationThatWokeNothingSaysSo(t *testing.T) {
	db, loop, rr := recLoop(t)
	logged := captureInfoLog(t)

	// The parent wrote into the child's own chat. Sender is the PARENT folder.
	if err := db.PutMessage(core.Message{ID: "d1", ChatJID: "web:eval/child",
		Sender: "eval", Content: "Task: do the thing", BotMsg: true, FromMe: true,
		Timestamp: time.Now().UTC(), Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.processGroupMessages("web:eval/child"); err != nil {
		t.Fatalf("process: %v", err)
	}

	if len(rr.runs) != 0 {
		t.Errorf("a container ran for an all-bot batch: %+v", rr.runs)
	}
	out := logged()
	if !strings.Contains(out, "delegation woke nothing") {
		t.Errorf("a cross-folder delegation was dropped silently:\n%s", out)
	}
	if !strings.Contains(out, "eval/child") {
		t.Errorf("the notice does not name the chat:\n%s", out)
	}
}

// An agent's OWN output is the ordinary all-bot batch and must stay silent, or
// every turn a folder takes would log a false alarm about itself.
func TestDispatch_AnAgentsOwnOutputIsDroppedQuietly(t *testing.T) {
	db, loop, _ := recLoop(t)
	logged := captureInfoLog(t)

	if err := db.PutMessage(core.Message{ID: "o1", ChatJID: "web:eval/child",
		Sender: "eval/child", Content: "my own reply", BotMsg: true, FromMe: true,
		Timestamp: time.Now().UTC(), Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.processGroupMessages("web:eval/child"); err != nil {
		t.Fatalf("process: %v", err)
	}
	if strings.Contains(logged(), "delegation woke nothing") {
		t.Errorf("a folder's own output logged a false alarm:\n%s", logged())
	}
}

// A route-token chat's JID is ambiguous by grammar: `web:acme/tok` reads as
// folder `acme/tok` while its mint recorded `acme`. Parsing the folder out of
// the JID therefore made a folder's OWN reply into its own chat compare
// unequal, and the delegation notice fired once per reply, forever. The chat's
// folder is READ from the mint record (BUGS L2, the L4/L1 class).
func TestDispatch_ARouteTokenChatsOwnReplyIsNotADelegation(t *testing.T) {
	db, loop, _ := recLoop(t)
	const jid = "web:acme/tok"
	if err := db.store().InsertRouteToken("raw-token-acme", store.RouteToken{
		JID: jid, OwnerFolder: "acme", TargetFolder: "acme",
	}); err != nil {
		t.Fatalf("mint: %v", err)
	}
	logged := captureInfoLog(t)

	// acme's own reply into the chat its own token delivers to.
	if err := db.PutMessage(core.Message{ID: "o1", ChatJID: jid,
		Sender: "acme", Content: "my own reply", BotMsg: true, FromMe: true,
		Timestamp: time.Now().UTC(), Verb: "message"}); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.processGroupMessages(jid); err != nil {
		t.Fatalf("process: %v", err)
	}
	if strings.Contains(logged(), "delegation woke nothing") {
		t.Errorf("a route-token chat's own reply logged a false alarm:\n%s", logged())
	}
}
