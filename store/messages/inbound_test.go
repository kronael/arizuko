package messages

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/storetest"
)

func acceptRow(t *testing.T, s *store.Store, jid, id string, at time.Time) bool {
	t.Helper()
	ok, err := PutInbound(context.Background(), s, InboundRow{ChatJID: jid, ID: id, ReceivedAt: at, Body: id})
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func inboundIDs(t *testing.T, s *store.Store, jid string) []string {
	t.Helper()
	rows, err := InboundRows(context.Background(), s, jid)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ChatJID + "/" + row.ID
	}
	return ids
}

// A chat's accepted rows come back in the order routd received them, and a
// chat whose jid is a prefix of another's does not read the other's rows.
func TestInboundRowsAreOneChatsInArrivalOrder(t *testing.T) {
	s := storetest.OpenMem(t)
	now := time.Now().UTC()
	acceptRow(t, s, "slack:T/C", "z-first", now)
	acceptRow(t, s, "slack:T/C", "a-second", now.Add(time.Millisecond))
	acceptRow(t, s, "slack:T/CC", "other", now)
	got := inboundIDs(t, s, "slack:T/C")
	want := []string{"slack:T/C/z-first", "slack:T/C/a-second"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("rows of slack:T/C = %v, want %v", got, want)
	}
	if all := inboundIDs(t, s, ""); len(all) != 3 {
		t.Fatalf("every chat's rows = %v, want 3", all)
	}
}

// A repeated id is refused while the first row waits, so one delivery sent
// twice is one row.
func TestInboundRefusesARepeatedID(t *testing.T) {
	s := storetest.OpenMem(t)
	now := time.Now().UTC()
	if !acceptRow(t, s, "web:a", "m1", now) {
		t.Fatal("the first row was refused")
	}
	if acceptRow(t, s, "web:a", "m1", now.Add(time.Second)) {
		t.Fatal("a repeated id was stored twice")
	}
	rows, err := InboundRows(context.Background(), s, "web:a")
	if err != nil || len(rows) != 1 || !rows[0].ReceivedAt.Equal(now) {
		t.Fatalf("rows = %+v, err %v; want the first row only", rows, err)
	}
}

// The append takes the accepted row with it, and an id that is already stored
// takes the row and leaves the stored message as it was.
func TestAppendInboundRemovesTheAcceptedRow(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const jid = "web:a"
	acceptRow(t, s, jid, "m1", now)
	m := core.Message{ID: "m1", ChatJID: jid, Sender: "u", Content: "first", Timestamp: now}
	if err := AppendInbound(ctx, s, m, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := inboundIDs(t, s, jid); len(got) != 0 {
		t.Fatalf("the append left %v", got)
	}
	acceptRow(t, s, jid, "m1", now.Add(time.Second))
	m.Content = "second"
	if err := AppendInbound(ctx, s, m, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := inboundIDs(t, s, jid); len(got) != 0 {
		t.Fatalf("a repeated id left its accepted row: %v", got)
	}
	stored, ok := MessageByID(s, jid, "m1")
	if !ok || stored.Content != "first" {
		t.Fatalf("stored = %+v, ok %v; the first row is authoritative", stored, ok)
	}
}

// The chat flag rides the append: the sender's statement is stored, a sender
// that states none leaves it, and a stated false clears it.
func TestAppendInboundWritesTheStatedChatFlag(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const jid = "telegram:group/1"
	yes, no := true, false
	steps := []struct {
		id    string
		state *bool
		want  bool
	}{{"m1", &yes, true}, {"m2", nil, true}, {"m3", &no, false}, {"m4", nil, false}}
	for i, step := range steps {
		m := core.Message{ID: step.id, ChatJID: jid, Sender: "u", Content: "x",
			Timestamp: now.Add(time.Duration(i) * time.Second)}
		if err := AppendInbound(ctx, s, m, step.state, nil); err != nil {
			t.Fatal(err)
		}
		got, err := chats.ChatIsGroup(s, jid)
		if err != nil || got != step.want {
			t.Fatalf("after %s: is_group = %v, err %v; want %v", step.id, got, err, step.want)
		}
	}
}
