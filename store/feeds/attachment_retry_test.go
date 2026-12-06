package feeds

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"github.com/kronael/arizuko/store/turns"
)

func TestAttachmentRetryExactDueAndFence(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	a := core.Message{ID: "same", ChatJID: "one", Sender: "user", Content: "one", Timestamp: now, Attachments: "[]"}
	b := a
	b.ChatJID = "two"
	b.Content = "two"
	for _, m := range []core.Message{a, b} {
		if err := messages.PutMessage(s, m); err != nil {
			t.Fatal(err)
		}
	}
	first, ok, err := ReadAttachmentRetry(ctx, s, a)
	if err != nil || !ok {
		t.Fatalf("read: %v %v", ok, err)
	}
	decision := retry.Next(0, retry.Failure{Kind: "transient"}, now, time.Time{})
	ok, err = DeferAttachments(ctx, s, first, decision, "")
	if err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	if rows, err := DueAttachments(ctx, s, now); err != nil || len(rows) != 0 {
		t.Fatalf("early due: %v %v", rows, err)
	}
	if rows, err := DueAttachments(ctx, s, decision.NextAt); err != nil || len(rows) != 1 || rows[0].Message.ChatJID != a.ChatJID {
		t.Fatalf("due: %v %v", rows, err)
	}
	if ok, err := CompleteAttachments(ctx, s, first, "stale"); err != nil || ok {
		t.Fatalf("stale commit: %v %v", ok, err)
	}
	current, ok, err := ReadAttachmentRetry(ctx, s, a)
	if err != nil || !ok {
		t.Fatal(err)
	}
	terminal := retry.Decision{Failures: 10, Stop: true}
	if ok, err := DeferAttachments(ctx, s, current, terminal, "unavailable"); err != nil || !ok {
		t.Fatalf("terminal: %v %v", ok, err)
	}
	if rows, err := DueAttachments(ctx, s, decision.NextAt.Add(time.Hour)); err != nil || len(rows) != 0 {
		t.Fatalf("terminal due: %v %v", rows, err)
	}
	pointers, err := s.Obj().Query(ctx, objstore.Query{Entity: objstore.IndexEntity, Partition: "attachments/due"})
	if err != nil || len(pointers) != 0 {
		t.Fatalf("terminal pointers: %v %v", pointers, err)
	}
	terminalState, _, err := ReadAttachmentRetry(ctx, s, a)
	if err != nil || terminalState.State != "failed" {
		t.Fatalf("terminal state: %+v %v", terminalState, err)
	}
	other, ok, err := ReadAttachmentRetry(ctx, s, b)
	if err != nil || !ok || other.Message.Content != "two" || other.State != "" {
		t.Fatalf("other chat: %+v %v", other, err)
	}
}

func TestAttachmentRetryArchive(t *testing.T) {
	src := storetest.OpenMem(t)
	defer src.Close()
	dst := storetest.OpenMem(t)
	defer dst.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	pending := core.Message{ID: "pending", ChatJID: "chat", Sender: "user", Content: "pending", Timestamp: now, Attachments: "[]"}
	failed := pending
	failed.ID = "failed"
	failed.Timestamp = now.Add(time.Second)
	for _, m := range []core.Message{pending, failed} {
		if err := messages.PutMessage(src, m); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []core.Message{pending, failed} {
		snapshot, _, err := ReadAttachmentRetry(ctx, src, m)
		if err != nil {
			t.Fatal(err)
		}
		decision := retry.Decision{Failures: 1, NextAt: now.Add(time.Minute)}
		if m.ID == "failed" {
			decision = retry.Decision{Failures: 10, Stop: true}
		}
		if ok, err := DeferAttachments(ctx, src, snapshot, decision, "unavailable"); err != nil || !ok {
			t.Fatalf("defer: %v %v", ok, err)
		}
	}
	var buf bytes.Buffer
	if _, err := messages.ExportMessagesJSONL(ctx, src, &buf); err != nil {
		t.Fatal(err)
	}
	if _, _, refused, err := messages.ImportMessagesJSONL(ctx, dst, &buf, 0); err != nil || len(refused) != 0 {
		t.Fatalf("import: %v %v", refused, err)
	}
	got, _, err := ReadAttachmentRetry(ctx, dst, failed)
	if err != nil || got.State != "failed" || got.Failures != 10 || got.Message.Attachments != "[]" || got.Message.Content != "unavailable" {
		t.Fatalf("failed: %+v %v", got, err)
	}
	due, err := DueAttachments(ctx, dst, now.Add(2*time.Minute))
	if err != nil || len(due) != 1 || due[0].Message.ID != "pending" {
		t.Fatalf("due: %+v %v", due, err)
	}
}

func TestAttachmentRetryObservedRevision(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	m := core.Message{ID: "one", ChatJID: "chat", Sender: "user", Content: "input", Timestamp: now, Attachments: "[]"}
	if err := messages.PutMessage(s, m); err != nil {
		t.Fatal(err)
	}
	stale, _, err := ReadAttachmentRetry(ctx, s, m)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.Messages, Key: stale.Observed.Key, Attrs: map[string]string{"test_change": "1"}}); err != nil || !ok {
		t.Fatalf("update: %v %v", ok, err)
	}
	if ok, err := CompleteAttachments(ctx, s, stale, "stale"); err != nil || ok {
		t.Fatalf("revision: %v %v", ok, err)
	}
}

type attachmentOwnerRace struct {
	objstore.Store
	owner   *store.Store
	message core.Message
	key     objstore.Key
	fired   bool
	err     error
}

func (r *attachmentOwnerRace) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	rows, err := r.Store.Query(ctx, q)
	if q.Entity == schema.TurnContexts && !r.fired {
		r.fired = true
		admission := &turns.TurnAdmission{InputLast: messages.MessageCursor(r.message), InputKeys: []objstore.Key{r.key}}
		var ok bool
		ok, r.err = turns.OpenTurnContext(r.owner, "turn", "demo", "", r.message.ChatJID, r.message.Sender, "", admission)
		if r.err == nil && !ok {
			r.err = fmt.Errorf("turn acquisition refused")
		}
	}
	return rows, err
}

func TestAttachmentRetirementFencesNewOwner(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	msg := core.Message{ID: "owned", ChatJID: "chat", Sender: "user", Content: "input", Timestamp: now, Attachments: "[]"}
	if err := messages.PutMessage(s, msg); err != nil {
		t.Fatal(err)
	}
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	snapshot, _, err := ReadAttachmentRetry(ctx, s, msg)
	if err != nil {
		t.Fatal(err)
	}
	decision := retry.Decision{Failures: 1, NextAt: now.Add(-time.Second)}
	if ok, err := DeferAttachments(ctx, s, snapshot, decision, ""); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	if err := chats.SetAgentCursor(s, msg.ChatJID, messages.MessageCursor(msg)); err != nil {
		t.Fatal(err)
	}
	race := &attachmentOwnerRace{Store: s.Obj(), owner: s, message: msg, key: snapshot.Observed.Key}
	if _, err := DueAttachments(ctx, store.NewOver(race), now); err != nil {
		t.Fatal(err)
	}
	if !race.fired || race.err != nil {
		t.Fatalf("acquire: %v %v", race.fired, race.err)
	}
	current, _, err := ReadAttachmentRetry(ctx, s, msg)
	if err != nil || current.State != "pending" {
		t.Fatalf("new owner lost attachment work: %+v %v", current, err)
	}
}

func TestAttachmentRetryDueKeepsSameIDAcrossChats(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, chat := range []string{"one", "two"} {
		msg := core.Message{ID: "same", ChatJID: chat, Sender: "user", Timestamp: now, Attachments: "[]"}
		if err := messages.PutMessage(s, msg); err != nil {
			t.Fatal(err)
		}
		snap, _, err := ReadAttachmentRetry(ctx, s, msg)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := DeferAttachments(ctx, s, snap, retry.Decision{Failures: 1, NextAt: now}, ""); err != nil || !ok {
			t.Fatalf("defer: %v %v", ok, err)
		}
	}
	due, err := DueAttachments(ctx, s, now)
	if err != nil || len(due) != 2 || due[0].Message.ChatJID == due[1].Message.ChatJID {
		t.Fatalf("due: %+v %v", due, err)
	}
}

func TestAttachmentRetryBoundedAndRestart(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	var dueMsg core.Message
	for i := range 41 {
		msg := core.Message{ID: fmt.Sprintf("m%d", i), ChatJID: "chat", Sender: "user", Timestamp: now, Attachments: "[]"}
		stored, err := messages.AppendMessage(s, msg)
		if err != nil {
			t.Fatal(err)
		}
		snap, found, err := ReadAttachmentRetry(ctx, s, msg)
		if err != nil || !found || snap.Observed.Key.Sort != messages.MessageCursor(stored) {
			t.Fatalf("coordinate: %+v %v", snap, err)
		}
		next := now.Add(time.Hour)
		if i == 0 {
			next = now.Add(time.Minute)
			dueMsg = stored
		}
		if ok, err := DeferAttachments(ctx, s, snap, retry.Decision{Failures: 3, NextAt: next}, ""); err != nil || !ok {
			t.Fatalf("defer: %v %v", ok, err)
		}
	}
	reopened := store.NewOver(raw)
	work, _, err := ReadAttachmentRetry(ctx, reopened, dueMsg)
	if err != nil || work.Failures != 3 || !work.NextAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("reopen: %+v %v", work, err)
	}
	counter := &storetest.ReadCounter{Store: raw}
	rows, err := DueAttachments(ctx, store.NewOver(counter), now.Add(2*time.Minute))
	if err != nil || len(rows) != 1 || rows[0].Message.ID != dueMsg.ID || counter.Rows > 4 {
		t.Fatalf("due: rows=%+v selected=%d err=%v", rows, counter.Rows, err)
	}
}

func TestAttachmentRetryObservedPayload(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	ctx := context.Background()
	for _, attr := range []string{messages.AttrMsgContent, messages.AttrMsgAttachments} {
		msg := core.Message{ID: attr, ChatJID: "chat", Sender: "user", Content: "input", Timestamp: time.Now().UTC(), Attachments: "[]"}
		if err := messages.PutMessage(s, msg); err != nil {
			t.Fatal(err)
		}
		stale, _, err := ReadAttachmentRetry(ctx, s, msg)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.Messages, Key: stale.Observed.Key, Attrs: map[string]string{attr: "new"}}); err != nil || !ok {
			t.Fatalf("update: %v %v", ok, err)
		}
		latest, _, err := ReadAttachmentRetry(ctx, s, msg)
		if err != nil {
			t.Fatal(err)
		}
		stale.Observed.Attrs[objstore.IndexRevision] = latest.Observed.Attrs[objstore.IndexRevision]
		if ok, err := CompleteAttachments(ctx, s, stale, "stale"); err != nil || ok {
			t.Fatalf("%s stale: %v %v", attr, ok, err)
		}
	}
}

func TestAttachmentRetryRejectsPartialState(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	ctx := context.Background()
	msg := core.Message{ID: "partial", ChatJID: "chat", Timestamp: time.Now().UTC(), Attachments: "[]"}
	if err := messages.PutMessage(s, msg); err != nil {
		t.Fatal(err)
	}
	key, err := messages.MessageKeyOf(msg)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.Messages, Key: key, Attrs: map[string]string{messages.AttachmentFailures: "0"}}); err != nil || !ok {
		t.Fatalf("seed: %v %v", ok, err)
	}
	if _, _, err := ReadAttachmentRetry(ctx, s, msg); err == nil {
		t.Fatal("partial retry state was accepted")
	}
}

func TestEnrichMessage(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	atts := `[{"mime":"audio/ogg","filename":"voice.ogg","url":"http://teled:9001/files/xyz","size":512}]`
	now := time.Now()
	m := core.Message{
		ID: "enr1", ChatJID: "tg:1", Sender: "user",
		Content: "[Voice message]", Timestamp: now, Attachments: atts,
	}
	if err := messages.PutMessage(s, m); err != nil {
		t.Fatal(err)
	}

	snapshot, found, err := ReadAttachmentRetry(context.Background(), s, m)
	if err != nil || !found {
		t.Fatalf("read attachment: %v %v", found, err)
	}
	if ok, err := CompleteAttachments(context.Background(), s, snapshot, "[Voice message]\n<attachment path=\"/groups/main/media/voice.ogg\" mime=\"audio/ogg\" filename=\"voice.ogg\" transcript=\"hello world\"/>"); err != nil || !ok {
		t.Fatalf("complete: %v %v", ok, err)
	}

	msgs, err := messages.NewMessagesForChat(context.Background(), s, "tg:1", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Attachments != "" {
		t.Errorf("attachments should be cleared after enrich, got %q", msgs[0].Attachments)
	}
	if !strings.Contains(msgs[0].Content, "<attachment") {
		t.Errorf("enriched content should contain attachment XML, got %q", msgs[0].Content)
	}
}
