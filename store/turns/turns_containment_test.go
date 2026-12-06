package turns

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

type failingTurnRead struct{ objstore.Store }

func (f failingTurnRead) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.TurnContexts {
		return nil, errors.New("turn read failed")
	}
	return f.Store.Query(ctx, q)
}

func TestActiveProgressReturnsContextReadError(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := messages.PutMessage(s, core.Message{ID: "status", ChatJID: "web:a", Topic: "t", TurnID: "turn", BotMsg: true, Verb: schema.VerbStatus, Content: "working", Timestamp: time.Now()}); err != nil {
		t.Fatal(err)
	}
	failing := store.NewOver(failingTurnRead{Store: s.Obj()})
	if _, err := messages.ActiveProgress(failing, "web:a", "t", ""); err == nil {
		t.Fatal("turn read error was hidden")
	}
}

// A turn id is guessable and is not proof of ownership: TurnFrames must bind
// the turn to its chat. The HTTP face proved this separately (webd/turn.go
// authorizeTurn), the MCP face did not, so the same query served both a
// contained and an uncontained caller. Containment belongs in the query.
func TestTurnFrames_DoesNotCrossChats(t *testing.T) {
	s := storetest.OpenMem(t)

	put := func(id, jid, turnID string) {
		t.Helper()
		if err := messages.PutMessage(s, core.Message{
			ID: id, ChatJID: jid, Sender: "bot", Name: "bot",
			Content: "frame " + id, Timestamp: time.Now(), TurnID: turnID,
			BotMsg: true,
		}); err != nil {
			t.Fatal(err)
		}
	}
	put("m-a", "web:tenant-a", "turn-a")
	put("m-b", "web:tenant-b", "turn-b")

	// Own turn: visible.
	own, err := messages.TurnFrames(s, "web:tenant-a", "turn-a", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(own) != 1 {
		t.Fatalf("own turn returned %d frames, want 1", len(own))
	}

	// Another tenant's turn id, with our own JID: nothing.
	foreign, err := messages.TurnFrames(s, "web:tenant-a", "turn-b", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(foreign) != 0 {
		t.Errorf("foreign turn returned %d frames, want 0 — turn id alone must not grant a read", len(foreign))
	}

	// An empty JID must match nothing rather than everything.
	none, err := messages.TurnFrames(s, "", "turn-a", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Errorf("empty chat_jid returned %d frames, want 0", len(none))
	}

	// The afterID paging branch carries the same predicate.
	page, err := messages.TurnFrames(s, "web:tenant-a", "turn-b", "m-b", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 0 {
		t.Errorf("paged foreign turn returned %d frames, want 0", len(page))
	}
}

func TestActiveProgressScopeLifecycleAndPageCapacity(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	jid, topic := "web:tenant-a", "thread"
	for _, turn := range []string{"live", "retry", "done", "expired"} {
		if _, err := OpenTurnContext(s, turn, "demo", topic, jid, "u", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	for turn, state := range map[string]string{"retry": schema.TurnPendingRetry, "done": schema.TurnDone, "expired": schema.TurnExpired} {
		if err := SetTurnState(s, turn, state); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Now().Add(-10 * time.Minute)
	put := func(id, turn, rowTopic, verb string, at time.Time) {
		t.Helper()
		if err := messages.PutMessage(s, core.Message{ID: id, ChatJID: jid, Topic: rowTopic, TurnID: turn, BotMsg: true, Verb: verb, Content: id, Timestamp: at}); err != nil {
			t.Fatal(err)
		}
	}
	put("active", "live", topic, schema.VerbStatus, base)
	put("retry", "retry", topic, schema.VerbStatus, base.Add(time.Second))
	put("foreign-topic", "live", "other", schema.VerbStatus, base.Add(2*time.Second))
	for i := range 100 {
		put(fmt.Sprintf("normal-%03d", i), "", topic, "", base.Add(time.Duration(i+3)*time.Second))
	}
	for i := range 110 {
		put(fmt.Sprintf("dead-%03d", i), "done", topic, schema.VerbStatus, base.Add(time.Duration(i+120)*time.Second))
	}
	put("expired", "expired", topic, schema.VerbStatus, base.Add(240*time.Second))
	put("missing", "missing", topic, schema.VerbStatus, base.Add(241*time.Second))
	normal, err := messages.MessagesByThread(s, jid, topic, time.Now(), 100)
	if err != nil || len(normal) != 100 {
		t.Fatalf("normal page %d: %v", len(normal), err)
	}
	active, err := messages.ActiveProgress(s, jid, topic, "")
	if err != nil || len(active) != 2 {
		t.Fatalf("active: %+v %v", active, err)
	}
	foreign, err := messages.ActiveProgress(s, "web:other", topic, "live")
	if err != nil || len(foreign) != 0 {
		t.Fatalf("foreign: %+v %v", foreign, err)
	}
	if err := SetTurnState(s, "live", schema.TurnDone); err != nil {
		t.Fatal(err)
	}
	active, err = messages.ActiveProgress(s, jid, "", "live")
	if err != nil || len(active) != 0 {
		t.Fatalf("ended: %+v %v", active, err)
	}
}

// A progress line is live scaffolding: a turn's replay never returns it, so a
// browser that reloads after the turn ended does not get the line back.
func TestTurnFrames_OmitsTheProgressLine(t *testing.T) {
	s := storetest.OpenMem(t)
	const jid = "web:tenant-a"
	now := time.Now()
	for i, row := range []core.Message{
		{ID: "line", Verb: schema.VerbStatus, Content: "✓ working"},
		{ID: "answer", Content: "the answer"},
	} {
		row.ChatJID, row.TurnID, row.BotMsg = jid, "turn-a", true
		row.Timestamp = now.Add(time.Duration(i) * time.Second)
		if err := messages.PutMessage(s, row); err != nil {
			t.Fatal(err)
		}
	}
	frames, err := messages.TurnFrames(s, jid, "turn-a", "", 200)
	if err != nil || len(frames) != 1 || frames[0].ID != "answer" {
		t.Fatalf("replay = %+v, err %v; want only the answer", frames, err)
	}
}

type turnReadCounter struct {
	objstore.Store
	reads int
}

func (c *turnReadCounter) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.TurnContexts {
		c.reads++
	}
	return c.Store.Query(ctx, q)
}

// A chat's ended turns left their status rows cleared or final, and the phase
// alone decides them, so a page load reads no turn_context for them; one live
// turn costs one read (BUGS L830).
func TestActiveProgressReadsNoEndedTurn(t *testing.T) {
	s := storetest.OpenMem(t)
	const jid, topic = "web:a", "t"
	base := time.Now().Add(-time.Hour)
	for i := range 50 {
		phase := "cleared"
		if i == 0 {
			phase = "final"
		}
		if err := messages.PutMessage(s, core.Message{
			ID: fmt.Sprintf("status-%02d", i), ChatJID: jid, Topic: topic,
			TurnID: fmt.Sprintf("turn-%02d", i), BotMsg: true, Verb: schema.VerbStatus,
			StatusPhase: phase, Content: "done", Timestamp: base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := messages.PutMessage(s, core.Message{
		ID: "status-live", ChatJID: jid, Topic: topic, TurnID: "live", BotMsg: true,
		Verb: schema.VerbStatus, StatusPhase: "progress", Content: "working", Timestamp: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	counter := &turnReadCounter{Store: s.Obj()}
	active, err := messages.ActiveProgress(store.NewOver(counter), jid, topic, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[0].ID != "status-00" {
		t.Fatalf("active = %+v, want only the final row", active)
	}
	if counter.reads != 1 {
		t.Fatalf("turn_context reads = %d, want 1 (the live turn)", counter.reads)
	}
}
