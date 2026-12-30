package routd

import (
	"context"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/obs"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// A real successful reaction already owns an audit row, not a chat message.
// Its failure or an action on a foreign turn cannot satisfy this turn.
func TestDeliveredReadsSocialAction(t *testing.T) {
	for _, kind := range []string{"like", "failed", "foreign"} {
		t.Run(kind, func(t *testing.T) {
			db, dl, srv := socialSrv(t)
			if err := turns.SetTurnAddressed(db.Store, "t1", true); err != nil {
				t.Fatal(err)
			}
			if kind == "like" {
				bound := socialTurn()
				sock := t.TempDir() + "/gated.sock"
				stop, err := ipc.ServeMCP(sock, srv.buildRoutdFns(bound), srv.buildStoreFns(bound), "demo", true, 0, "")
				if err != nil {
					t.Fatal(err)
				}
				defer stop()
				if _, msg := callToolOverSock(t, sock, "like", map[string]any{"chatJid": "slack:T/C/U", "targetId": "p9", "reaction": "👍"}); msg != "" {
					t.Fatal(msg)
				}
				if dl.reacts != 1 || countBots(t, db, "slack:T/C/U") != 0 {
					t.Fatal("reaction changed the chat-message model")
				}
			} else {
				id, outcome := "t1", audit.OutcomeError
				if kind == "foreign" {
					id, outcome = "other", audit.OutcomeOK
				}
				if _, err := audit.EmitTo(context.Background(), db.Obj(), audit.Event{Category: audit.CategoryAgent, Action: "message.like", Actor: "folder:demo", Folder: "demo", TurnID: id, Outcome: outcome}); err != nil {
					t.Fatal(err)
				}
			}
			tc, _ := turns.TurnContextOf(db.Store, "t1")
			delivered, err := turn.Delivered(db.Store, tc)
			if err != nil || delivered != (kind == "like") {
				t.Fatalf("delivered=%v err=%v", delivered, err)
			}
		})
	}
}

// A submission closes the answered turn, and a duplicate sends nothing again.
func TestSubmitTurnRecordsOnce(t *testing.T) {
	db := memDB(t)
	dl := &recChannel{}
	srv := NewServer(db, nil, dl, nil, 0, "")
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", "tg:1", "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := turns.SetTurnAddressed(db.Store, "t1", true); err != nil {
		t.Fatal(err)
	}
	req := apiv1.TurnResult{TurnID: "t1", SessionID: "s1", Status: "success"}
	srv.replyForTest(t, "t1", "tg:1", "the answer")
	for range 2 {
		if ack, err := srv.recordTurnResult("t1", req); err != nil || !ack.OK {
			t.Fatalf("ack=%+v err=%v", ack, err)
		}
	}
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	if !db.TurnResultRecorded("demo", "t1") || tc.State != schema.TurnDone || len(dl.sends) != 1 || db.SessionID("demo", "") != "s1" {
		t.Fatalf("completion tc=%+v sends=%+v", tc, dl.sends)
	}
}

// Silence is the agent's decision and posts nothing, addressed or not. A failure
// and a timeout reach the chat.
func TestSubmitTurnCompletionOutcomes(t *testing.T) {
	for _, tt := range []struct {
		name, status, trigger, notice string
		addressed, progress, timedOut bool
	}{
		{name: "addressed silent", status: "success", addressed: true},
		{name: "ambient", status: "success"},
		{name: "isolated", status: "success", trigger: "timed-isolated:cron"},
		{name: "error", status: "error", addressed: true, progress: true},
		{name: "timeout", status: "success", addressed: true, timedOut: true, notice: turn.RenderStatus(turn.Status{Phase: "timeout"})},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := memDB(t)
			dl := &recChannel{}
			srv := NewServer(db, nil, dl, nil, 0, "")
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", "tg:1", tt.trigger, "", nil); err != nil {
				t.Fatal(err)
			}
			if err := turns.SetTurnAddressed(db.Store, "t1", tt.addressed); err != nil {
				t.Fatal(err)
			}
			if tt.progress {
				if err := srv.mcpSubmitStatus("t1", "working"); err != nil {
					t.Fatal(err)
				}
			}
			before := unansweredTurns(t)
			req := apiv1.TurnResult{TurnID: "t1", SessionID: "s1", Status: tt.status, TimedOut: tt.timedOut}
			for range 2 {
				ack, err := srv.recordTurnResult("t1", req)
				if err != nil || !ack.OK {
					t.Fatalf("ack=%+v err=%v", ack, err)
				}
			}
			var notices int
			for _, send := range dl.sends {
				if send.text == tt.notice && tt.notice != "" {
					notices++
				}
			}
			want := 0
			if tt.notice != "" {
				want = 1
			}
			if tt.notice == "" && !tt.progress && len(dl.sends) != 0 {
				t.Fatalf("a silent turn reached the chat: %+v", dl.sends)
			}
			if notices != want {
				t.Fatalf("notices=%d want=%d sends=%+v", notices, want, dl.sends)
			}
			if got := unansweredTurns(t) - before; (got == 1) != (tt.name == "addressed silent") || got > 1 {
				t.Fatalf("unanswered turns counted = %v", got)
			}
			tc, _ := turns.TurnContextOf(db.Store, "t1")
			if !db.TurnResultRecorded("demo", "t1") || tc.State != schema.TurnDone {
				t.Fatalf("not completed: %+v", tc)
			}
			if tt.progress {
				row, ok := messages.LastStatusRow(db.Store, "tg:1", "t1")
				if !ok || row.Content != turn.RenderStatus(turn.Status{Phase: "final", Cause: "Agent could not complete the request"}) {
					t.Fatalf("progress=%+v exists=%v", row, ok)
				}
			}
			if tt.trigger != "" && db.SessionID("demo", "") != "" {
				t.Fatal("isolated lineage overwritten")
			}
		})
	}
}

// unansweredTurns reads arizuko_unanswered_turns_total of folder demo.
func unansweredTurns(t *testing.T) float64 {
	t.Helper()
	t.Setenv("METRICS_ENABLED", "true")
	rec := httptest.NewRecorder()
	obs.MetricsHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	_, rest, found := strings.Cut(rec.Body.String(), `arizuko_unanswered_turns_total{folder="demo"} `)
	if !found {
		return 0
	}
	line, _, _ := strings.Cut(rest, "\n")
	n, err := strconv.ParseFloat(line, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
