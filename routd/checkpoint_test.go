package routd

import (
	"context"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// Checkpoints and both ceiling paths create one bound successor behind pending work and preserve native sessions.
func TestCheckpointContinuation(t *testing.T) {
	for _, mode := range []string{"checkpoint", "checkpoint_transport", "guest_ceiling", "transport_ceiling", "busy", "normal"} {
		for _, harness := range []string{"claude", "codex", "pi", "isolated"} {
			t.Run(mode+"/"+harness, func(t *testing.T) {
				db := memDB(t)
				if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
					t.Fatal(err)
				}
				doSetRoutes(t, db, []core.Route{{Match: "platform=slack", Target: "demo"}})
				const jid = "slack:T/C/U"
				const topic = "pr/485"
				sender := "slack:user"
				if harness == "isolated" {
					sender = core.IsolatedSenderPrefix + "task"
					if err := chats.SetSession(db.Store, "demo", topic, "chat-session"); err != nil {
						t.Fatal(err)
					}
				}
				var srv *Server
				var requests []runedv1.RunRequest
				deliver := &recChannel{}
				native := harness + "-native-session"
				runner := &recoveryRunner{run: runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
					requests = append(requests, req)
					if len(requests) > 1 {
						if mode == "busy" && len(requests) == 2 {
							return runedv1.RunOutcome{Busy: true}, nil
						}
						if !strings.Contains(req.MessageBatch, "Continue the work in this same session") {
							t.Fatal(req.MessageBatch)
						}
						srv.replyForTest(t, req.TurnID, jid, "done")
						if _, err := srv.recordTurnResult(req.TurnID, apiv1.TurnResult{Status: "success", SessionID: native}); err != nil {
							t.Fatal(err)
						}
						return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
					}
					if _, err := srv.submitStatus(ipc.TurnStatus{TurnID: req.TurnID, SessionID: native}); err != nil {
						t.Fatal(err)
					}
					if harness == "isolated" {
						current, _ := turns.TurnContextOf(db.Store, req.TurnID)
						if current.SessionID != native || db.SessionID("demo", topic) != "chat-session" {
							t.Fatal("isolated session changed chat lineage")
						}
					} else if got := db.SessionID("demo", topic); got != native {
						t.Fatalf("live session = %q", got)
					}
					if mode == "transport_ceiling" {
						return runedv1.RunOutcome{}, context.DeadlineExceeded
					}
					if mode == "guest_ceiling" {
						return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Terminal: true, TimedOut: true}, nil
					}
					srv.replyForTest(t, req.TurnID, jid, "summary")
					for range 2 {
						if _, err := srv.recordTurnResult(req.TurnID, apiv1.TurnResult{Status: "success", SessionID: native, Checkpoint: mode != "normal"}); err != nil {
							t.Fatal(err)
						}
					}
					if mode == "checkpoint_transport" {
						return runedv1.RunOutcome{}, &net.OpError{Op: "read", Err: syscall.ECONNRESET}
					}
					return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
				})}
				loop := NewLoop(db, runner, LoopConfig{MaxAgents: 1, Channels: deliver})
				loop.sessionIdle = time.Nanosecond
				loop.StopQueue()
				srv = NewServer(db, nil, deliver, nil, 0, "")
				srv.loop = loop
				if err := db.PutMessage(core.Message{ID: "work", ChatJID: jid, Topic: topic, Sender: sender, Content: "finish the PR", Timestamp: time.Now().Add(-time.Minute), Hops: 1, LinkContext: "original link instructions"}); err != nil {
					t.Fatal(err)
				}
				loop.q.Reserve("holder", "other", "", false, "")
				loop.q.Reserve("waiting-chat", "demo", "", false, "waiting")
				loop.q.Release("holder")
				if err := loop.processGroupMessages(jid); err != nil {
					t.Fatal(err)
				}
				id := turn.CheckpointTurnID("work")
				next, ok := turns.TurnContextOf(db.Store, id)
				if mode == "normal" {
					if ok {
						t.Fatal("normal completion enqueued a continuation")
					}
					return
				}
				if !ok || next.Folder != "demo" || next.Topic != topic || next.ChatJID != jid || next.Trigger != sender || next.RetryCount != 0 || next.TriggerMsgID != "work" {
					t.Fatalf("continuation = %+v, exists=%t", next, ok)
				}
				if len(loop.q.Waiting()) != 2 || loop.q.Waiting()[0] != "waiting-chat" || loop.q.Waiting()[1] != turn.DeferredWorkPrefix+id {
					t.Fatalf("queue = %q", loop.q.Waiting())
				}
				current, _ := turns.TurnContextOf(db.Store, "work")
				if _, err := loop.q.Complete(current, runedv1.RunOutcome{TimedOut: true}, nil, turn.Work{}); err != nil {
					t.Fatal(err)
				}
				if len(loop.q.Waiting()) != 2 {
					t.Fatal("duplicate continuation")
				}
				if err := db.PutMessage(core.Message{ID: "unread", ChatJID: jid, Topic: topic, Sender: "slack:user", Content: "new input", Timestamp: time.Now()}); err != nil {
					t.Fatal(err)
				}
				if err := loop.replay(id); err != nil {
					t.Fatal(err)
				}
				wantRuns := 2
				if mode == "busy" {
					pending, _ := turns.TurnContextOf(db.Store, id)
					if pending.State != schema.TurnPendingRetry || pending.RetryCount != 1 {
						t.Fatalf("busy continuation=%+v", pending)
					}
					loop.q.SetClock(func() time.Time { return pending.NextAttemptAt })
					if err := loop.replay(id); err != nil {
						t.Fatal(err)
					}
					wantRuns = 3
				}
				if len(requests) != wantRuns || requests[len(requests)-1].SessionID != native {
					t.Fatalf("resumed requests = %+v", requests)
				}
				unread, _ := messages.MessageByID(db.Store, jid, "unread")
				if db.GetAgentCursor(jid) >= messages.MessageCursor(unread) {
					t.Fatal("continuation consumed unread input")
				}
				if control, exists, err := turns.ReadTurnControl(context.Background(), db.Store); err != nil || exists && control.Phase != "closed" {
					t.Fatalf("checkpoint opened failure circuit: %+v, %v", control, err)
				}
			})
		}
	}
}

// The eighth continuation stops once; only a new non-bot message in the same topic resets the guard.
func TestCheckpointGuard(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	loop := NewLoop(db, nil, LoopConfig{Channels: dl})
	loop.StopQueue()
	srv.loop = loop
	base := time.Now().Add(-time.Minute)
	if err := db.PutMessage(core.Message{ID: "start", ChatJID: progressJID, Sender: "slack:user",
		Content: "work", Timestamp: base.Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		if err := db.PutMessage(core.Message{ID: turn.CheckpointTurnID(fmt.Sprint(i)), ChatJID: progressJID,
			Sender: messages.SystemSender, BotMsg: true, Timestamp: base.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, message := range []core.Message{
		{ID: "bot-summary", ChatJID: progressJID, Sender: "demo", BotMsg: true, Timestamp: base.Add(10 * time.Second)},
		{ID: "other-topic", ChatJID: progressJID, Topic: "other", Sender: "slack:user", Timestamp: base.Add(11 * time.Second)},
	} {
		if err := db.PutMessage(message); err != nil {
			t.Fatal(err)
		}
	}
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	start, _ := messages.MessageByID(db.Store, progressJID, "start")
	tc.InputLast = messages.MessageCursor(start)
	if count, err := loop.q.ContinuationCount(tc); err != nil || count != 8 {
		messages, _ := db.MessagesBefore(progressJID, "", 100)
		t.Fatalf("continuation count=%d, err=%v, messages=%+v", count, err, messages)
	}
	for range 2 {
		if err := loop.q.ContinueTurn(tc); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := turns.TurnContextOf(db.Store, turn.CheckpointTurnID("t1")); ok {
		t.Fatal("guard enqueued ninth continuation")
	}
	notices := 0
	for _, message := range dl.sentMsgs() {
		if strings.Contains(message.text, "Work stopped after eight continuations") {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("stop notices=%d", notices)
	}
	if err := db.PutMessage(core.Message{ID: "resume", ChatJID: progressJID, Sender: "slack:user", Timestamp: time.Now()}); err != nil {
		t.Fatal(err)
	}
	tc.InputLast = db.GetAgentCursor(progressJID)
	if tc.InputLast == "" {
		message, _ := messages.MessageByID(db.Store, progressJID, "resume")
		tc.InputLast = messages.MessageCursor(message)
	}
	if err := loop.q.ContinueTurn(tc); err != nil {
		t.Fatal(err)
	}
	if _, ok := turns.TurnContextOf(db.Store, turn.CheckpointTurnID("t1")); !ok {
		t.Fatal("new message did not reset guard")
	}
}

// A delivered stop prevents a stale checkpoint callback from creating a successor.
func TestCheckpointAfterStop(t *testing.T) {
	dl := &recChannel{}
	db, _ := newProgressTurn(t, dl, "")
	loop := NewLoop(db, &recoveryRunner{}, LoopConfig{Channels: dl})
	loop.StopQueue()
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	if _, err := loop.q.Cancel(tc.Folder, func(turns.TurnContext) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if err := loop.q.ContinueTurn(tc); err != nil {
		t.Fatal(err)
	}
	if _, exists := turns.TurnContextOf(db.Store, turn.CheckpointTurnID(tc.TurnID)); exists {
		t.Fatal("stopped work continued")
	}
}

// Restart recovery schedules an acknowledged checkpoint once while retaining its bound topic and caller.
func TestCheckpointRecovery(t *testing.T) {
	db, _, _, tc, _ := deferredFixture(t)
	if ok, err := turns.ClaimDeferredTurn(t.Context(), db.Store, tc, "attempt", tc.NextAttemptAt); err != nil || !ok {
		t.Fatalf("claim=%t, %v", ok, err)
	}
	loop := NewLoop(db, &recoveryRunner{}, LoopConfig{})
	loop.StopQueue()
	srv := NewServer(db, nil, nil, nil, 0, "")
	srv.loop = loop
	if _, err := srv.recordTurnResult(tc.TurnID, apiv1.TurnResult{Status: "success", Checkpoint: true, SessionID: "native"}); err != nil {
		t.Fatal(err)
	}
	current, _ := turns.TurnContextOf(db.Store, tc.TurnID)
	if current.State != schema.TurnRunning {
		t.Fatalf("checkpoint closed before successor save: %+v", current)
	}
	for range 2 {
		if err := loop.q.Recover(true); err != nil {
			t.Fatal(err)
		}
	}
	next, ok := turns.TurnContextOf(db.Store, turn.CheckpointTurnID(tc.TurnID))
	if !ok || next.Topic != tc.Topic || next.Trigger != tc.Trigger || next.ReturnTo != tc.ReturnTo {
		t.Fatalf("recovered continuation=%+v", next)
	}
	if len(loop.q.Waiting()) != 1 {
		t.Fatalf("queue=%v", loop.q.Waiting())
	}
}

// A continuation in a root topic retains the real source message as its reply anchor.
func TestCheckpointReplyAnchor(t *testing.T) {
	dl := &recChannel{}
	db, _ := newProgressTurn(t, dl, "")
	message := core.Message{ID: "real-source", ChatJID: progressJID, Sender: "slack:user", Timestamp: time.Now()}
	if err := db.PutMessage(message); err != nil {
		t.Fatal(err)
	}
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	tc.InputLast, tc.TriggerMsgID = messages.MessageCursor(message), message.ID
	if err := turns.SetTurnTriggerMsg(db.Store, tc.TurnID, message.ID); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetChatIsGroup(db.Store, progressJID, true); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetStickyTopic(db.Store, progressJID, "another-topic"); err != nil {
		t.Fatal(err)
	}
	runs := 0
	loop := NewLoop(db, runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		runs++
		current, _ := turns.TurnContextOf(db.Store, req.TurnID)
		place, err := turn.PlaceDelivery(db.Store, current, progressJID, "", true)
		if err != nil || place.ThreadRoot != message.ID {
			t.Fatalf("reply anchor=%+v, %v", place, err)
		}
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeOK}, nil
	}), LoopConfig{})
	loop.StopQueue()
	if err := loop.q.ContinueTurn(tc); err != nil {
		t.Fatal(err)
	}
	input, ok := messages.MessageByID(db.Store, progressJID, turn.CheckpointTurnID(tc.TurnID))
	if !ok || input.Topic != "" {
		t.Fatalf("continuation inherited the sticky topic: %+v", input)
	}
	if err := loop.replay(turn.CheckpointTurnID(tc.TurnID)); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("runs=%d", runs)
	}
}
