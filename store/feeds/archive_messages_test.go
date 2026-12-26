package feeds_test

// Message-history archive tests — cmd/arizuko/README.md + Finding 4.
//
// The fixture is routd's OWN tables, opened from the EXTERNAL test package:
// routd imports store, so an internal store test file could not import it back.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
)

type failArchiveFeed struct {
	objstore.Store
	stamp string
	fired bool
}

type failObservation struct {
	objstore.Store
	fired bool
}

func (s *failObservation) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if !s.fired && w.Entity == schema.Messages && w.Op == objstore.Update {
			s.fired = true
			return false, errors.New("injected observation failure")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestObserveMoveRetryIsAtomic(t *testing.T) {
	base := routdMessages(t)
	m, err := messages.AppendMessage(base, core.Message{
		ID: "move", ChatJID: "web:world", RoutedTo: "old", BotMsg: true,
		Content: "body", Timestamp: time.Unix(100, 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	fault := &failObservation{Store: base.Obj()}
	st := store.NewOver(fault)
	if err := feeds.MarkMessagesObserved(t.Context(), st, "new", []core.Message{m}); err == nil || !fault.fired {
		t.Fatalf("fault fired = %v, error = %v", fault.fired, err)
	}
	for range 2 {
		if err := feeds.MarkMessagesObserved(t.Context(), st, "new", []core.Message{m}); err != nil {
			t.Fatal(err)
		}
	}
	for folder, want := range map[string]int{"old": 0, "new": 1} {
		rows, err := base.Obj().Query(t.Context(), objstore.Query{Entity: schema.MessageFolders, Partition: folder})
		if err != nil || len(rows) != want {
			t.Fatalf("%s feed = %d, error = %v; want %d", folder, len(rows), err, want)
		}
	}
}

func (s *failArchiveFeed) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if !s.fired && w.Entity == schema.MessageFolders && w.Key.Sort == s.stamp {
			s.fired = true
			return false, errors.New("injected feed failure")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestImportMessagesRetryAfterFeedFailure(t *testing.T) {
	base := routdMessages(t)
	stamp := ts(t, "10:00")
	fault := &failArchiveFeed{Store: base.Obj(), stamp: schema.MsgStamp(stamp, "c")}
	st := store.NewOver(fault)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, id := range []string{"a", "b", "c"} {
		if err := enc.Encode(messages.ArchiveMessageRow{
			ID: id, ChatJID: "web:world", Timestamp: stamp, RoutedTo: "world", Content: id,
		}); err != nil {
			t.Fatal(err)
		}
	}
	data := buf.Bytes()
	n, _, _, err := messages.ImportMessagesJSONL(t.Context(), st, bytes.NewReader(data), 500)
	if err == nil || !fault.fired || n != 2 {
		t.Fatalf("first import = %d, error = %v, fault fired = %v; want 2 and an error", n, err, fault.fired)
	}
	n, _, _, err = messages.ImportMessagesJSONL(t.Context(), st, bytes.NewReader(data), 500)
	if err != nil || n != 1 {
		t.Fatalf("retry = %d, error = %v; want 1", n, err)
	}
	rows, err := base.Obj().Query(t.Context(), objstore.Query{Entity: schema.MessageFolders, Partition: "world"})
	if err != nil || len(rows) != 3 || countMessages(t, base, "web:world") != 3 {
		t.Fatalf("feed rows = %d, error = %v; want three messages and feed rows", len(rows), err)
	}
	if n, _, err := feeds.FolderActivity(t.Context(), base, "world"); err != nil || n != 3 {
		t.Fatalf("folder count = %d, error = %v; want three", n, err)
	}
}

func TestImportDuplicateMessageCoordinates(t *testing.T) {
	for _, batchSize := range []int{1, 2} {
		t.Run(fmt.Sprint(batchSize), func(t *testing.T) {
			st := routdMessages(t)
			row := messages.ArchiveMessageRow{
				ID: "same", ChatJID: "web:world", Timestamp: ts(t, "10:00"),
				Content: "first", RoutedTo: "world",
			}
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			for _, content := range []string{"first", "second", "third"} {
				row.Content = content
				if err := enc.Encode(row); err != nil {
					t.Fatal(err)
				}
			}
			n, _, refused, err := messages.ImportMessagesJSONL(t.Context(), st, &buf, batchSize)
			if err != nil || n != 1 || len(refused) != 0 {
				t.Fatalf("imported = %d, refused = %v, error = %v", n, refused, err)
			}
			msg, ok := messages.MessageByID(st, row.ChatJID, row.ID)
			if !ok || msg.Content != "first" {
				t.Fatalf("message = %+v, found = %v; want first row", msg, ok)
			}
			if n, _, err := feeds.FolderActivity(t.Context(), st, "world"); err != nil || n != 1 {
				t.Fatalf("folder count = %d, error = %v; want one", n, err)
			}
		})
	}
}

func TestImportRejectsUnknownDeliveryStatus(t *testing.T) {
	st := routdMessages(t)
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(messages.ArchiveMessageRow{
		ID: "bad", ChatJID: "web:world", Timestamp: ts(t, "10:00"), Status: "pendng",
	}); err != nil {
		t.Fatal(err)
	}
	n, _, refused, err := messages.ImportMessagesJSONL(t.Context(), st, &buf, 500)
	if err == nil || n != 0 || len(refused) != 0 {
		t.Fatalf("imported = %d, refused = %v, error = %v", n, refused, err)
	}
}

func TestImportRejectsMalformedDeliveryTimestamps(t *testing.T) {
	for _, name := range []string{"next_attempt_at", "expires_at", "queued_at"} {
		t.Run(name, func(t *testing.T) {
			st := routdMessages(t)
			var buf bytes.Buffer
			for _, m := range []messages.ArchiveMessageRow{
				{ID: "healthy", ChatJID: "web:world", Timestamp: ts(t, "10:00"), Status: core.MessageStatusPending},
				{ID: "bad", ChatJID: "web:world", Timestamp: ts(t, "10:01"), Status: core.MessageStatusPending,
					Delivery: map[string]string{name: "garbage"}},
			} {
				if err := json.NewEncoder(&buf).Encode(m); err != nil {
					t.Fatal(err)
				}
			}
			n, _, refused, err := messages.ImportMessagesJSONL(t.Context(), st, &buf, 500)
			if err == nil || !strings.Contains(err.Error(), name) || n != 0 || len(refused) != 0 {
				t.Fatalf("imported=%d refused=%v error=%v", n, refused, err)
			}
			if n := countMessages(t, st, "web:world"); n != 0 {
				t.Fatalf("invalid batch persisted %d messages", n)
			}
		})
	}
}

// archiveOf writes the archive document an OLDER instance left: one JSON object
// per row, timestamps verbatim.
func archiveOf(t *testing.T, rows []messages.ArchiveMessageRow) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, m := range rows {
		if err := enc.Encode(m); err != nil {
			t.Fatalf("render %s: %v", m.ID, err)
		}
	}
	return buf.Bytes()
}

// ts renders a time on the fixtures' shared day through core.TS. A fixture is a
// writer: one that hand-formats this column brings a second format to it, which
// is the defect under test rather than a way to set it up (L97).
func ts(t *testing.T, hhmm string) string {
	t.Helper()
	v, err := time.Parse(time.RFC3339, "2026-08-27T"+hhmm+":00Z")
	if err != nil {
		t.Fatalf("fixture time %q: %v", hhmm, err)
	}
	return core.TS(v)
}

// routdMessages hands back routd's own tables, wrapped as the owner the archive
// lane is a method on.
func routdMessages(t *testing.T) *store.Store {
	t.Helper()
	db, err := routd.OpenMem()
	if err != nil {
		t.Fatalf("routd.OpenMem: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return store.NewOver(db.Obj())
}

// insertMsg seeds one message through the LIVE writer: the delivery status
// decides whether the row owes a delivery at all, and `is_observed` is the
// folder feed's stamp rather than a column. A fixture that wrote the item by
// hand could build one the daemon cannot.
func insertMsg(t *testing.T, st *store.Store, m messages.ArchiveMessageRow) {
	t.Helper()
	ctx := context.Background()
	at, err := messages.ReadMessageInstant(m.Timestamp)
	if err != nil {
		t.Fatalf("seed message %s: %v", m.ID, err)
	}
	msg := core.Message{
		ID: m.ID, ChatJID: m.ChatJID, Sender: m.Sender, Name: m.SenderName,
		Content: m.Content, Timestamp: at, FromMe: m.IsFromMe, BotMsg: m.IsBotMessage,
		ForwardedFrom: m.ForwardedFrom, ReplyToID: m.ReplyToID, ReplyToText: m.ReplyToText,
		ReplyToSender: m.ReplyToSender, ReplyToThread: m.ReplyToThread, Topic: m.Topic, Title: m.Title, RoutedTo: m.RoutedTo, Verb: m.Verb,
		Attachments: m.Attachments, Source: m.Source, TurnID: m.TurnID,
		PlatformID: m.PlatformID, ChatName: m.ChatName, Errored: m.Errored,
		LinkContext: m.LinkContext,
	}
	status := m.Status
	if status == "" {
		status = core.MessageStatusSent
	}
	if err := feeds.PutOutbound(ctx, st, msg, status); err != nil {
		t.Fatalf("seed message %s: %v", m.ID, err)
	}
	if m.IsObserved {
		if err := feeds.MarkMessagesObserved(ctx, st, m.RoutedTo, []core.Message{msg}); err != nil {
			t.Fatalf("observe message %s: %v", m.ID, err)
		}
	}
}

// countMessages counts ONE chat's rows. `messages` is an entity, so the count
// is a partition read rather than a column query.
func countMessages(t *testing.T, st *store.Store, chatJID string) int {
	t.Helper()
	msgs, err := messages.MessagesSince(st, chatJID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return len(msgs)
}

// A restore that loses a column loses it silently: the rows are all there and
// the count matches. Every field, including each of the four booleans, has to
// survive the JSONL round trip.
func TestMessagesRoundTripEveryColumn(t *testing.T) {
	srcSt := routdMessages(t)
	full := messages.ArchiveMessageRow{
		ID: "m1", ChatJID: "slack:C1", Sender: "u7", SenderName: "Alice",
		Content: "hello", Timestamp: ts(t, "10:00"),
		IsFromMe: true, IsBotMessage: true, ForwardedFrom: "slack:C0",
		ReplyToID: "m0", ReplyToText: "earlier", ReplyToSender: "u8", ReplyToThread: "th-1",
		Topic: "design", Title: "Chosen title", RoutedTo: "acme/eng", Verb: "reply",
		Attachments: `[{"n":1}]`, Source: "platform", IsObserved: true,
		TurnID: "t-1", Status: core.MessageStatusFailed, PlatformID: "p-1",
		ChatName: "#eng", Errored: true, LinkContext: "ctx",
	}
	// A second row with every boolean the other way, so a swapped or dropped
	// flag cannot pass by matching the first row's value.
	sparse := messages.ArchiveMessageRow{
		ID: "m2", ChatJID: "slack:C1", Sender: "u9",
		Content: "bare", Timestamp: ts(t, "10:01"),
	}
	// The attempt count lives on the delivery item rather than the message, and
	// only exhausting the retries puts one there: the row is seeded pending and
	// driven to the dead-letter set the way a real send fails. A dead letter that
	// restores claiming never to have been tried is the shape this pins.
	owed := full
	owed.Status = core.MessageStatusPending
	insertMsg(t, srcSt, owed)
	insertMsg(t, srcSt, sparse)

	dying := core.Message{ID: full.ID, ChatJID: full.ChatJID,
		Timestamp: mustInstant(t, full.Timestamp)}
	for range 10 {
		pending, ok, err := feeds.PendingDelivery(t.Context(), srcSt, dying)
		if err != nil || !ok {
			t.Fatalf("pending delivery: %v %v", ok, err)
		}
		if _, _, err := feeds.RecordDeliveryFailure(context.Background(), srcSt, pending, retry.Failure{Kind: "transient"}); err != nil {
			t.Fatalf("record a delivery failure: %v", err)
		}
	}

	var buf bytes.Buffer
	n, err := messages.ExportMessagesJSONL(context.Background(), srcSt, &buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if n != 2 {
		t.Fatalf("exported %d rows, want 2", n)
	}
	if lines := strings.Count(strings.TrimSpace(buf.String()), "\n") + 1; lines != 2 {
		t.Errorf("JSONL has %d lines for 2 rows", lines)
	}

	dstSt := routdMessages(t)
	imported, touched, refused, err := messages.ImportMessagesJSONL(context.Background(), dstSt, bytes.NewReader(buf.Bytes()), 0)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if imported != 2 {
		t.Fatalf("imported %d rows, want 2", imported)
	}
	if !touched["slack:C1"] || len(touched) != 1 {
		t.Errorf("touched = %v, want just slack:C1", touched)
	}
	if len(refused) != 0 {
		t.Errorf("refused %v from an archive whose every timestamp is renderable", refused)
	}

	var back bytes.Buffer
	if _, err := messages.ExportMessagesJSONL(context.Background(), dstSt, &back); err != nil {
		t.Fatalf("re-export: %v", err)
	}
	if back.String() != buf.String() {
		t.Errorf("the round trip changed the rows\n src: %s\ndest: %s", buf.String(), back.String())
	}

	dead, err := feeds.DeadLetters(context.Background(), dstSt, "", 0)
	if err != nil {
		t.Fatalf("read the restored dead letters: %v", err)
	}
	if len(dead) != 1 {
		t.Fatalf("%d dead letters restored, want 1", len(dead))
	}
	if dead[0].Notice != retry.Notice("Delivery failed", retry.Decision{Stop: true}) {
		t.Fatalf("restored notice = %q", dead[0].Notice)
	}
	if dead[0].Attempts != 10 {
		t.Errorf("the restored dead letter reports %d attempts, want the 10 it cost",
			dead[0].Attempts)
	}
}

// mustInstant parses an archived timestamp or fails.
func mustInstant(t *testing.T, raw string) time.Time {
	t.Helper()
	at, err := messages.ReadMessageInstant(raw)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// "Idempotent bulk append, not rebuild": re-running the same archive, or
// restoring onto a target that already holds some of the same history, must
// be a no-op on rows already present — never a duplicate, never an error.
func TestMessagesImportIsIdempotentAndAppends(t *testing.T) {
	srcSt := routdMessages(t)
	insertMsg(t, srcSt, messages.ArchiveMessageRow{ID: "m1", ChatJID: "slack:C1", Sender: "u1", Content: "a", Timestamp: ts(t, "10:00")})
	insertMsg(t, srcSt, messages.ArchiveMessageRow{ID: "m2", ChatJID: "slack:C1", Sender: "u1", Content: "b", Timestamp: ts(t, "10:01")})

	var buf bytes.Buffer
	if _, err := messages.ExportMessagesJSONL(context.Background(), srcSt, &buf); err != nil {
		t.Fatal(err)
	}

	dstSt := routdMessages(t)
	// The target already holds m1, with DIFFERENT content: the existing row
	// must win, because it is the live one.
	insertMsg(t, dstSt, messages.ArchiveMessageRow{ID: "m1", ChatJID: "slack:C1", Sender: "u1", Content: "LIVE", Timestamp: ts(t, "10:00")})

	for pass := 1; pass <= 2; pass++ {
		if _, _, _, err := messages.ImportMessagesJSONL(context.Background(), dstSt, bytes.NewReader(buf.Bytes()), 0); err != nil {
			t.Fatalf("import pass %d: %v", pass, err)
		}
		if got := countMessages(t, dstSt, "slack:C1"); got != 2 {
			t.Fatalf("after pass %d the target holds %d rows, want 2", pass, got)
		}
	}

	live, ok := messages.MessageByID(dstSt, "slack:C1", "m1")
	if !ok {
		t.Fatal("the live row is gone")
	}
	if live.Content != "LIVE" {
		t.Errorf("the import overwrote a live row: content = %q, want LIVE", live.Content)
	}
}

// The batch bound exists so a multi-hour transfer does not run as a single
// write. Whatever the batch size, the result must be the same set of rows —
// including a final partial batch.
func TestMessagesImportBatchSizeDoesNotChangeTheResult(t *testing.T) {
	srcSt := routdMessages(t)
	for i, hhmm := range []string{"10:00", "10:01", "10:02", "10:03", "10:04", "10:05", "10:06"} {
		insertMsg(t, srcSt, messages.ArchiveMessageRow{
			ID:      string(rune('a' + i)),
			ChatJID: "slack:C1", Sender: "u1", Content: hhmm,
			Timestamp: ts(t, hhmm),
		})
	}
	var buf bytes.Buffer
	if _, err := messages.ExportMessagesJSONL(context.Background(), srcSt, &buf); err != nil {
		t.Fatal(err)
	}

	// 3 does not divide 7, so the last batch is partial — the case a flush
	// that only fires on a full batch would drop.
	for _, batch := range []int{1, 3, 500, 0, -1} {
		dstSt := routdMessages(t)
		n, _, _, err := messages.ImportMessagesJSONL(context.Background(), dstSt, bytes.NewReader(buf.Bytes()), batch)
		if err != nil {
			t.Fatalf("batch %d: %v", batch, err)
		}
		if n != 7 || countMessages(t, dstSt, "slack:C1") != 7 {
			t.Errorf("batch %d: reported %d, stored %d, want 7 and 7", batch, n, countMessages(t, dstSt, "slack:C1"))
		}
	}
}

// A truncated or corrupted archive must fail loudly. Silently stopping at the
// bad line would restore a partial history and report success.
func TestMessagesImportRejectsMalformedJSONL(t *testing.T) {
	dstSt := routdMessages(t)
	bad := `{"id":"m1","chat_jid":"slack:C1","sender":"u","content":"a","timestamp":"` + ts(t, "10:00") + `"}
{"id":"m2","chat_jid":
`
	if _, _, _, err := messages.ImportMessagesJSONL(context.Background(), dstSt, strings.NewReader(bad), 0); err == nil {
		t.Fatal("a truncated archive imported without an error")
	}
}

// DeriveAgentCursors

// cursorOf reads a chat's dispatch cursor through the entity, which is where it
// lives: the fixture asserts what the poll loop would read, not what a column
// holds (store/README.md).
func cursorOf(t *testing.T, st *store.Store, jid string) string {
	t.Helper()
	c, err := chats.AgentCursor(st, jid)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Without a cursor the poller re-opens every restored message as new: a turn
// per historical message, the agent answering the entire archive. The cursor
// is MAX(timestamp) over each restored chat.
func TestDeriveAgentCursorsParksThePollerAtTheEndOfTheHistory(t *testing.T) {
	dbSt := routdMessages(t)
	insertMsg(t, dbSt, messages.ArchiveMessageRow{ID: "a1", ChatJID: "slack:C1", Sender: "u", Content: "x", Timestamp: ts(t, "10:00")})
	insertMsg(t, dbSt, messages.ArchiveMessageRow{ID: "a2", ChatJID: "slack:C1", Sender: "u", Content: "y", Timestamp: ts(t, "12:00")})
	insertMsg(t, dbSt, messages.ArchiveMessageRow{ID: "b1", ChatJID: "slack:C2", Sender: "u", Content: "z", Timestamp: ts(t, "09:00")})

	n, err := chats.DeriveAgentCursors(context.Background(), dbSt, map[string]bool{"slack:C1": true, "slack:C2": true})
	if err != nil {
		t.Fatalf("DeriveAgentCursors: %v", err)
	}
	if n != 2 {
		t.Errorf("moved %d cursors, want 2", n)
	}
	// The cursor holds the newest message's WHOLE key: a bare instant sorts
	// below every message at it and would feed that instant again on every poll.
	if got, want := cursorOf(t, dbSt, "slack:C1"), schema.MsgStamp(ts(t, "12:00"), "a2"); got != want {
		t.Errorf("slack:C1 cursor = %q, want the newest message's key %q", got, want)
	}
	if got, want := cursorOf(t, dbSt, "slack:C2"), schema.MsgStamp(ts(t, "09:00"), "b1"); got != want {
		t.Errorf("slack:C2 cursor = %q, want %q", got, want)
	}

	// Nothing touched, nothing to do.
	if n, err := chats.DeriveAgentCursors(context.Background(), dbSt, nil); err != nil || n != 0 {
		t.Errorf("empty touched set gave (%d, %v), want (0, nil)", n, err)
	}
}

// The guard that makes a restore onto a LIVE target safe. Moving an existing
// cursor backward would re-open every message the poller already consumed —
// the agent replying to the whole recent history of a running instance.
func TestDeriveAgentCursorsNeverWalksALiveCursorBackward(t *testing.T) {
	dbSt := routdMessages(t)
	insertMsg(t, dbSt, messages.ArchiveMessageRow{ID: "old", ChatJID: "slack:C1", Sender: "u", Content: "x", Timestamp: ts(t, "08:00")})
	live := schema.MsgStamp(ts(t, "20:00"), "live")
	if err := chats.SetAgentCursor(dbSt, "slack:C1", live); err != nil {
		t.Fatal(err)
	}

	n, err := chats.DeriveAgentCursors(context.Background(), dbSt, map[string]bool{"slack:C1": true})
	if err != nil {
		t.Fatalf("DeriveAgentCursors: %v", err)
	}
	if got := cursorOf(t, dbSt, "slack:C1"); got != live {
		t.Fatalf("the live cursor was walked back to %q; the agent would answer its whole recent history", got)
	}
	if n != 0 {
		t.Errorf("reported %d cursors moved, want 0 — nothing changed", n)
	}

	// A restore that DOES extend the history past the live cursor moves it.
	insertMsg(t, dbSt, messages.ArchiveMessageRow{ID: "new", ChatJID: "slack:C1", Sender: "u", Content: "y", Timestamp: ts(t, "22:00")})
	if _, err := chats.DeriveAgentCursors(context.Background(), dbSt, map[string]bool{"slack:C1": true}); err != nil {
		t.Fatal(err)
	}
	if got, want := cursorOf(t, dbSt, "slack:C1"), schema.MsgStamp(ts(t, "22:00"), "new"); got != want {
		t.Errorf("cursor = %q, want it advanced to the new tail %q", got, want)
	}
}

// TestDeriveAgentCursorsDerivesEveryChatItCanAndSkipsTheRest is the resilience
// the sweep needs, and the reason is one row shape.
//
// An archive can carry a hand-written `not an instant at all`, and the import
// REFUSES such a row rather than writing an item with no position — so the chat
// it named is restored empty. The chats are swept in sorted order, and "slack:A"
// sorts before "slack:Z": a sweep that stopped at the empty chat would leave
// every alphabetically later chat with NO cursor at all, and the poll loop reads
// a restored history with no cursor as entirely unread — the state this
// operation exists to prevent (cmd/arizuko/README.md Finding 4).
func TestDeriveAgentCursorsDerivesEveryChatItCanAndSkipsTheRest(t *testing.T) {
	dbSt := routdMessages(t)
	doc := archiveOf(t, []messages.ArchiveMessageRow{
		{ID: "a1", ChatJID: "slack:A", Sender: "u", Content: "poked in by hand",
			Timestamp: "not an instant at all"},
		{ID: "z1", ChatJID: "slack:Z", Sender: "u", Content: "ordinary",
			Timestamp: ts(t, "12:00")},
	})
	_, touched, refused, err := messages.ImportMessagesJSONL(context.Background(), dbSt, bytes.NewReader(doc), 0)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(refused) != 1 || refused[0].ID != "a1" {
		t.Fatalf("refused = %v, want exactly the row with no position", refused)
	}

	moved, err := chats.DeriveAgentCursors(context.Background(), dbSt, touched)
	if err != nil {
		t.Fatalf("DeriveAgentCursors: %v", err)
	}
	if moved != 1 {
		t.Errorf("moved %d cursors, want 1 — the empty chat has none to move", moved)
	}
	if got, want := cursorOf(t, dbSt, "slack:Z"), schema.MsgStamp(ts(t, "12:00"), "z1"); got != want {
		t.Fatalf("the later chat's cursor = %q, want %q — one empty chat stopped the "+
			"sweep, and every chat after it reads its whole restored history as unread", got,
			want)
	}
	if got := cursorOf(t, dbSt, "slack:A"); got != "" {
		t.Errorf("the chat whose only row was refused carries the cursor %q", got)
	}
}

// TestDeriveAgentCursorsParksAtTheRenderedInstant pins the other half: the
// archive is where a foreign string is brought into the one layout, and the
// cursor is then COPIED from the key the import built.
//
// A rendered instant sorts at or above the raw value it came from, so the poller
// still parks at the end of the restored history, which is what this is for.
func TestDeriveAgentCursorsParksAtTheRenderedInstant(t *testing.T) {
	dbSt := routdMessages(t)
	// The shape routd/migrations/0044 deliberately leaves alone rather than
	// invent a zone for. Two rows carry it on krons today.
	const handWritten = "2026-04-02 12:38:47"
	doc := archiveOf(t, []messages.ArchiveMessageRow{
		{ID: "h1", ChatJID: "slack:H", Sender: "u", Content: "poked in by hand",
			Timestamp: handWritten},
	})
	if _, touched, _, err := messages.ImportMessagesJSONL(context.Background(), dbSt, bytes.NewReader(doc), 0); err != nil {
		t.Fatalf("import: %v", err)
	} else if _, err := chats.DeriveAgentCursors(context.Background(), dbSt, touched); err != nil {
		t.Fatalf("DeriveAgentCursors: %v", err)
	}
	got := cursorOf(t, dbSt, "slack:H")
	if want := schema.MsgStamp("2026-04-02T12:38:47.000000000Z", "h1"); got != want {
		t.Fatalf("cursor = %q, want the rendered instant's key %q", got, want)
	}
	if got <= handWritten {
		t.Errorf("the cursor %q sorts below the row %q it came from, so the poller re-feeds it",
			got, handWritten)
	}
}
