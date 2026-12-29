package routd

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
)

// --- Behavior 2: session-idle 2-day stale reset on spawn ------------------
// Mirrors gateway/session_idle_test.go {TestSessionIdleExpired,
// TestSpawnResetsStaleSession, TestSpawnKeepsFreshSession}.

func TestSessionIdleExpired(t *testing.T) {
	db, loop, _ := recLoop(t)
	const jid = "telegram:42"

	// No cursor yet: never expired (fresh chat, no session anyway).
	if loop.sessionIdleExpired(loop.db.GetAgentCursor(jid)) {
		t.Error("expected false for empty cursor")
	}

	// The cursor is a message key, so the instant is its lead.
	cursorAt := func(t time.Time) string { return schema.MsgStamp(core.TS(t), "m0") }

	// Cursor 1h ago: fresh.
	_ = chats.SetAgentCursor(db.Store, jid, cursorAt(time.Now().Add(-1*time.Hour)))
	if loop.sessionIdleExpired(loop.db.GetAgentCursor(jid)) {
		t.Error("expected false for 1h-old cursor")
	}

	// Cursor 3d ago: expired.
	_ = chats.SetAgentCursor(db.Store, jid, cursorAt(time.Now().Add(-3*24*time.Hour)))
	if !loop.sessionIdleExpired(loop.db.GetAgentCursor(jid)) {
		t.Error("expected true for 3d-old cursor")
	}

	// Just under the threshold: not expired (strict >).
	_ = chats.SetAgentCursor(db.Store, jid, cursorAt(time.Now().Add(-sessionIdleExpiry).Add(time.Second)))
	if loop.sessionIdleExpired(loop.db.GetAgentCursor(jid)) {
		t.Error("expected false for just-under-threshold cursor")
	}
}

// sidRunner captures the session_id routd ships to runed, the value the spawn
// resumes from.
type sidRunner struct{ gotSID string }

func (r *sidRunner) Run(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
	r.gotSID = req.SessionID
	return runedv1.RunOutcome{RunID: "r", Outcome: runedv1.OutcomeOK}, nil
}

// TestSpawnResetsStaleSession: a 3-day-old cursor with a stored session gets the
// session cleared before the spawn reads it, so the run starts under a fresh id.
func TestSpawnResetsStaleSession(t *testing.T) {
	db := memDB(t)
	rr := &sidRunner{}
	loop := NewLoop(db, rr, LoopConfig{})
	loop.StopQueue()

	const jid = "telegram:42"
	const folder = "main"
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: folder})
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: folder}})
	_ = chats.SetSession(db.Store, folder, "", "sid-week-old")

	now := time.Now().UTC()
	_ = db.PutMessage(core.Message{ID: "n1", ChatJID: jid, Sender: "u", Content: "hello", Timestamp: now, Verb: "message"})
	// Cursor predates the new message but is 3 days stale: the message is fed,
	// and the stale session is reset before the spawn reads it.
	_ = chats.SetAgentCursor(db.Store, jid, schema.MsgStamp(core.TS(now.Add(-3*24*time.Hour)), "m0"))

	if err := loop.processGroupMessages(jid); err != nil {
		t.Fatalf("process: %v", err)
	}
	if rr.gotSID == "" || rr.gotSID == "sid-week-old" {
		t.Errorf("stale session not reset: spawn resumed sid %q, want a fresh one", rr.gotSID)
	}
}

// TestSpawnKeepsFreshSession: an active chat resumes its stored session.
func TestSpawnKeepsFreshSession(t *testing.T) {
	db := memDB(t)
	rr := &sidRunner{}
	loop := NewLoop(db, rr, LoopConfig{})
	loop.StopQueue()

	const jid = "telegram:42"
	const folder = "main"
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: folder})
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: folder}})
	_ = chats.SetSession(db.Store, folder, "", "sid-active")

	now := time.Now().UTC()
	_ = db.PutMessage(core.Message{ID: "f1", ChatJID: jid, Sender: "u", Content: "hello", Timestamp: now, Verb: "message"})
	_ = chats.SetAgentCursor(db.Store, jid, core.TS(now.Add(-2*time.Hour)))

	if err := loop.processGroupMessages(jid); err != nil {
		t.Fatalf("process: %v", err)
	}
	if rr.gotSID != "sid-active" {
		t.Errorf("fresh session not resumed: spawn got sid %q, want sid-active", rr.gotSID)
	}
}

// --- Behavior 5: self-routed dispatch cannot re-echo ----------------------
// gated guarded a LocalChannel self-echo loop (sloth 2026-05-10). The split has
// no LocalChannel: outbound is a bot row (stripped from triggers) delivered via
// the turn.Channels, and delegation (resolveTarget) refuses a self-target. This test
// documents/guards that a folder cannot re-enqueue an inbound to itself.

func TestSelfRoutedDispatchCannotReEcho(t *testing.T) {
	db, loop, rr := recLoop(t)
	const folder = "main"
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: folder})

	// resolveTarget refuses every self-target shape: a reply routed back to self,
	// a sticky pinned to self, and a route resolving to self.
	now := time.Now().UTC()
	_ = db.PutMessage(core.Message{ID: "bot1", ChatJID: folder, Sender: folder, Content: "out",
		BotMsg: true, RoutedTo: folder, Timestamp: now})
	replyToSelf := core.Message{ID: "u1", ChatJID: folder, Sender: "u", Content: "thanks", ReplyToID: "bot1"}
	if tgt := loop.resolveTarget(folder, replyToSelf, folder); tgt != "" {
		t.Errorf("reply routed to self delegated to %q, want \"\" (no self-echo)", tgt)
	}
	_ = chats.SetStickyGroup(db.Store, folder, folder)
	if tgt := loop.resolveTarget(folder, core.Message{ChatJID: folder, Sender: "u"}, folder); tgt != "" {
		t.Errorf("sticky-to-self delegated to %q, want \"\"", tgt)
	}
	_ = chats.SetStickyGroup(db.Store, folder, "")
	doSetRoutes(t, db, []core.Route{{Match: "", Target: folder}})
	if tgt := loop.resolveTarget(folder, core.Message{ChatJID: folder, Sender: "u"}, folder); tgt != "" {
		t.Errorf("route-to-self delegated to %q, want \"\"", tgt)
	}

	// A bot reply on the folder's own JID is never fed back as a trigger:
	// processGroupMessages strips bot rows. Process the bot-only chat → no run.
	if err := loop.processGroupMessages(folder); err != nil || len(rr.runs) != 0 {
		t.Errorf("bot-only chat triggered a run (runs=%d err=%v); self-echo must be impossible", len(rr.runs), err)
	}
}

// Sessions are per topic: recent traffic in one topic does not keep another
// topic's three-day-old session alive.
func TestIdleResetReadsTheTurnsOwnTopic(t *testing.T) {
	for _, c := range []struct {
		name, turn, other string
		turnAge, otherAge time.Duration
		reset             bool
	}{
		{"idle topic beside a busy one", "a", "b", 72 * time.Hour, time.Hour, true},
		{"idle main topic beside a busy thread", "", "b", 72 * time.Hour, time.Hour, true},
		{"busy topic beside an idle one", "b", "a", time.Hour, 72 * time.Hour, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := memDB(t)
			rr := &sidRunner{}
			loop := NewLoop(db, rr, LoopConfig{})
			loop.StopQueue()
			const jid, folder = "telegram:42", "main"
			_ = groups.PutGroupRow(db.Store, core.Group{Folder: folder})
			doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: folder}})
			now := time.Now().UTC()
			var cursor string
			for _, row := range []core.Message{
				{ID: "turn-old", Topic: c.turn, Timestamp: now.Add(-c.turnAge)},
				{ID: "other-old", Topic: c.other, Timestamp: now.Add(-c.otherAge)},
			} {
				row.ChatJID, row.Sender, row.Content = jid, "u", "earlier"
				_ = db.PutMessage(row)
				cursor = max(cursor, messages.MessageCursor(row))
			}
			_ = chats.SetAgentCursor(db.Store, jid, cursor)
			_ = chats.SetSession(db.Store, folder, c.turn, "sid-old")
			_ = db.PutMessage(core.Message{ID: "new", ChatJID: jid, Topic: c.turn, Sender: "u",
				Content: "again", Timestamp: now})

			if err := loop.processGroupMessages(jid); err != nil {
				t.Fatalf("process: %v", err)
			}
			if got := rr.gotSID != "sid-old"; got != c.reset {
				t.Errorf("session %q: reset = %v, want %v", rr.gotSID, got, c.reset)
			}
		})
	}
}
