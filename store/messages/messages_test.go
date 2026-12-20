package messages

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestCursorInstant(t *testing.T) {
	want := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		cursor string
		ok     bool
	}{
		{schema.MsgStamp(core.TS(want), "id"), true},
		{"missing-separator", false},
		{schema.MsgStamp("invalid-time", "id"), false},
	} {
		got, ok := CursorInstant(tc.cursor)
		if ok != tc.ok || (ok && !got.Equal(want)) {
			t.Errorf("CursorInstant(%q) = %v, %v", tc.cursor, got, ok)
		}
	}
}

func TestAppendMessageLateRedeliveryBounded(t *testing.T) {
	// Redelivery resolves its stored identity regardless of chat history.
	s, raw := storetest.OpenRaw(t)
	base := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	const jid = "web:late-bounded"
	for i := range 300 {
		if err := PutMessage(s, core.Message{
			ID: fmt.Sprint(i), ChatJID: jid, Content: "message body",
			Timestamp: base.Add(time.Duration(i+1) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	original := core.Message{ID: "late", ChatJID: jid, Timestamp: base}
	first, err := AppendMessage(s, original)
	if err != nil {
		t.Fatal(err)
	}
	reads := &storetest.ReadCounter{Store: raw}
	counted := store.NewOver(reads)
	got, err := AppendMessage(counted, original)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Timestamp.Equal(first.Timestamp) {
		t.Errorf("redelivery instant = %s, want %s", got.Timestamp, first.Timestamp)
	}
	if reads.Rows > 2 {
		t.Fatalf("redelivery read %d rows, want at most two", reads.Rows)
	}
	reads.Rows = 0
	if _, err := AppendMessage(counted, core.Message{
		ID: "on-time", ChatJID: jid, Timestamp: first.Timestamp.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	if reads.Rows > 4 {
		t.Fatalf("on-time append read %d rows, want at most four", reads.Rows)
	}
}

func TestAppendMessageLateRedelivery(t *testing.T) {
	// A redelivered late message keeps one row at its first stored instant.
	s := storetest.OpenMem(t)
	base := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	anchor := base.Add(time.Minute)
	if err := PutMessage(s, core.Message{
		ID: "anchor", ChatJID: "web:late", Timestamp: anchor,
	}); err != nil {
		t.Fatal(err)
	}
	original := core.Message{
		ID: "late", ChatJID: "web:late", Timestamp: base,
	}
	first, err := AppendMessage(s, original)
	if err != nil {
		t.Fatal(err)
	}
	if want := anchor.Add(time.Nanosecond); !first.Timestamp.Equal(want) {
		t.Fatalf("first stored instant = %s, want %s", first.Timestamp, want)
	}
	if err := PutMessage(s, core.Message{
		ID: "later", ChatJID: original.ChatJID,
		Timestamp: anchor.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := AppendMessage(s, original)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Timestamp.Equal(first.Timestamp) {
		t.Errorf("redelivery instant = %s, want %s", got.Timestamp, first.Timestamp)
	}
	rows, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Messages, Partition: original.ChatJID, Project: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, row := range rows {
		if _, id, ok := schema.MsgCoord(row.Key.Sort); ok && id == original.ID {
			count++
		}
	}
	if count != 1 {
		t.Errorf("rows for %s in %s = %d, want 1",
			original.ID, original.ChatJID, count)
	}
}

// BotRepliesSince returns only the agent's outbound rows after a cutoff — the
// inverse of MessagesSince. Used by `arizuko send` operator-direct mode to show
// the agent's reply to a CLI-injected message.
func TestBotRepliesSince(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	base := time.Now().Truncate(time.Second)

	mustPut := func(m core.Message) {
		if err := PutMessage(s, m); err != nil {
			t.Fatalf("put %s: %v", m.ID, err)
		}
	}
	// The rows are appended in the order they happened, because an append takes
	// the chat's next position and an out-of-order fixture would be re-stamped
	// onto the tail (store.appendInstant).
	// bot reply BEFORE the cutoff — excluded
	mustPut(core.Message{ID: "old", ChatJID: "web:krons", Sender: "bot", Content: "stale", Timestamp: base.Add(-time.Hour), BotMsg: true})
	// operator inbound (not a bot row) — must be excluded
	mustPut(core.Message{ID: "in", ChatJID: "web:krons", Sender: "operator", Content: "draft tweets", Timestamp: base, Verb: "mention"})
	// agent replies (bot rows) after the cutoff — included, oldest first
	mustPut(core.Message{ID: "b1", ChatJID: "web:krons", Sender: "bot", Content: "tweet 1", Timestamp: base.Add(2 * time.Second), BotMsg: true})
	mustPut(core.Message{ID: "b2", ChatJID: "web:krons", Sender: "bot", Content: "tweet 2", Timestamp: base.Add(3 * time.Second), BotMsg: true})
	// bot reply on a different jid — excluded
	mustPut(core.Message{ID: "other", ChatJID: "web:happy", Sender: "bot", Content: "elsewhere", Timestamp: base.Add(2 * time.Second), BotMsg: true})

	got, err := BotRepliesSince(s, "web:krons", base, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("replies = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].Content != "tweet 1" || got[1].Content != "tweet 2" {
		t.Errorf("order/content = %q, %q", got[0].Content, got[1].Content)
	}
}

func TestPutAndGetMessage(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	now := time.Now()
	msg := core.Message{
		ID:        "m1",
		ChatJID:   "tg:123",
		Sender:    "alice",
		Name:      "Alice",
		Content:   "hello",
		Timestamp: now,
	}
	if err := PutMessage(s, msg); err != nil {
		t.Fatal(err)
	}

	msgs, err := NewMessagesForChat(context.Background(), s, "tg:123", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Content != "hello" {
		t.Fatalf("expected 'hello', got %q", msgs[0].Content)
	}
	// The watermark a consumer records is the message's own key, so the next
	// read of `> cursor` starts past it rather than at the same instant.
	if cursor := MessageCursor(msgs[0]); cursor != schema.MsgStamp(core.TS(now), "m1") {
		t.Fatalf("cursor = %q, want the message's own key", cursor)
	}
}

// A chat fed from its own watermark hands back only what landed after it.
func TestNewMessagesForChat_FeedsPastTheCursor(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	ctx := context.Background()
	now := time.Now()
	first := core.Message{ID: "m1", ChatJID: "tg:1", Sender: "user", Content: "hi",
		Timestamp: now}
	second := core.Message{ID: "m2", ChatJID: "tg:1", Sender: "user", Content: "again",
		Timestamp: now.Add(time.Second)}
	for _, m := range []core.Message{first, second} {
		if err := PutMessage(s, m); err != nil {
			t.Fatal(err)
		}
	}

	msgs, err := NewMessagesForChat(ctx, s, "tg:1", MessageCursor(first), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ID != "m2" {
		t.Fatalf("feed past the first message = %+v, want only m2", msgs)
	}

	// A LATE APPEND AT AN INSTANT THE CHAT HAS ALREADY USED takes the chat's
	// next position, so it lands above the tail instead of behind the cursor a
	// running turn is about to set — that burial lost eleven of twelve documents
	// of one Telegram upload (BUGS L103). AppendMessage answers the row as
	// stored, which is the only copy whose position is the real one.
	stored, err := AppendMessage(s, core.Message{ID: "m1-twin", ChatJID: "tg:1",
		Sender: "user", Content: "same instant", Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	msgs, err = NewMessagesForChat(ctx, s, "tg:1", MessageCursor(second), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ID != "m1-twin" {
		t.Fatalf("feed past m2 = %+v, want the late twin", msgs)
	}

	// And it is consumed ONCE: a bare instant would sort below its own key and
	// hand the whole second back on every poll.
	msgs, err = NewMessagesForChat(ctx, s, "tg:1", MessageCursor(stored), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 0 {
		t.Fatalf("feed past the twin = %+v, want nothing", msgs)
	}
}

// A RE-DELIVERY IS NOT A LATE ARRIVAL. The same id at the same instant is the
// same position, and the append-only log's ItemAbsent condition is the only
// dedup ingest has — routd mints `<adapter>-<idempotency-key>` for exactly this.
// A late append takes the chat's next position, so the re-delivery has to be
// told apart from a row that merely arrived out of order, or the platform's
// retry appends the message twice.
func TestPutMessage_RedeliveryIsStillANoOp(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	ctx := context.Background()
	now := time.Now()
	first := core.Message{ID: "tg-7", ChatJID: "tg:1", Sender: "user",
		Content: "hi", Timestamp: now}
	if err := PutMessage(s, first); err != nil {
		t.Fatal(err)
	}
	// A second row lands after it, so the re-delivery below is no longer the
	// chat's newest position — which is what makes the append-order rule apply.
	if err := PutMessage(s, core.Message{ID: "tg-8", ChatJID: "tg:1", Sender: "user",
		Content: "again", Timestamp: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	redelivered := first
	redelivered.Content = "hi (retried)"
	if err := PutMessage(s, redelivered); err != nil {
		t.Fatal(err)
	}

	msgs, err := NewMessagesForChat(ctx, s, "tg:1", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("chat holds %d rows, want 2: %+v", len(msgs), msgs)
	}
	if msgs[0].ID != "tg-7" || msgs[0].Content != "hi" {
		t.Errorf("first row = %+v; the first write is authoritative", msgs[0])
	}
}

func TestPutMessageAttachmentsRoundTrip(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	atts := `[{"mime":"image/jpeg","filename":"photo.jpg","url":"http://teled:9001/files/abc","size":1024}]`
	now := time.Now()
	if err := PutMessage(s, core.Message{
		ID: "att1", ChatJID: "tg:1", Sender: "user",
		Content: "look at this", Timestamp: now, Attachments: atts,
	}); err != nil {
		t.Fatal(err)
	}

	msgs, err := NewMessagesForChat(context.Background(), s, "tg:1", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].Attachments != atts {
		t.Errorf("attachments = %q, want %q", msgs[0].Attachments, atts)
	}
}

// Agent output with topic must appear in MessagesByTopic for web-chat history.
func TestAgentOutput_WritesTopicAndRoutedTo(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	if err := PutMessage(s, core.Message{
		ID: "out-t1", ChatJID: "web:main", Sender: "main",
		Content: "hi", Timestamp: time.Now(),
		FromMe: true, BotMsg: true, RoutedTo: "web:main",
		Topic: "t1",
	}); err != nil {
		t.Fatal(err)
	}

	msgs, err := MessagesByThread(s, "web:main", "t1", time.Now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Topic != "t1" || msgs[0].RoutedTo != "web:main" {
		t.Fatalf("agent output missing topic/routed_to: %+v", msgs)
	}
}

// Inbound messages with empty topic must inherit the chat's sticky topic
// so processWebTopics groups them alongside bot replies under the same topic.
func TestPutMessage_InheritsStickyTopic(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	jid := "web:main"
	if err := chats.SetStickyTopic(s, jid, "support"); err != nil {
		t.Fatal(err)
	}

	if err := PutMessage(s, core.Message{
		ID: "in-1", ChatJID: jid, Sender: "user",
		Content: "help", Timestamp: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	msgs, err := MessagesByThread(s, "web:main", "support", time.Now().Add(time.Second), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Topic != "support" {
		t.Fatalf("inbound did not inherit sticky topic: %+v", msgs)
	}
}

// MessagesByThread filters by both jid AND topic; messages from another chat
// or another thread on the same chat must not leak into the result.
func TestMessagesByThread_ScopedByJIDAndTopic(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	now := time.Now()
	rows := []core.Message{
		{ID: "a", ChatJID: "telegram:group/-100", Sender: "u1", Content: "in t1",
			Timestamp: now.Add(-3 * time.Minute), Topic: "t1"},
		{ID: "b", ChatJID: "telegram:group/-100", Sender: "u1", Content: "in t2",
			Timestamp: now.Add(-2 * time.Minute), Topic: "t2"},
		{ID: "c", ChatJID: "telegram:group/-200", Sender: "u1", Content: "other chat t1",
			Timestamp: now.Add(-1 * time.Minute), Topic: "t1"},
	}
	for _, m := range rows {
		if err := PutMessage(s, m); err != nil {
			t.Fatalf("put %s: %v", m.ID, err)
		}
	}

	got, err := MessagesByThread(s, "telegram:group/-100", "t1", time.Time{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("MessagesByThread mis-scoped: %+v", got)
	}
}

// TestAMergeOpensTheChatWithoutRefusingTheBatch is putMessage's chat-open.
//
// `chats` is the partition list the poll loop and the archive both walk, so a
// message in a chat it does not name is a message nothing ever feeds and nothing
// ever exports. The open used to sit OUTSIDE the message's batch because a
// create-if-absent refuses on the chat's second message and a refusal takes the
// whole batch with it; a Merge has nothing to refuse, so the chat and the
// message now land together.
func TestAMergeOpensTheChatWithoutRefusingTheBatch(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	for i, m := range []core.Message{
		{ID: "m-1", ChatJID: "slack:T/C", Sender: "alice", Timestamp: time.Now(), Verb: "message"},
		{ID: "m-2", ChatJID: "slack:T/C", Sender: "alice", Timestamp: time.Now().Add(time.Second), Verb: "message"},
	} {
		if err := PutMessage(s, m); err != nil {
			t.Fatalf("append message %d: %v", i, err)
		}
	}
	jids, err := s.ChatJIDs(ctx)
	if err != nil {
		t.Fatalf("read the chat list: %v", err)
	}
	if len(jids) != 1 || jids[0] != "slack:T/C" {
		t.Fatalf("the chat list is %v, want one slack:T/C", jids)
	}
	// A bot row opens the chat.
	if err := PutMessage(s, core.Message{
		ID: "m-3", ChatJID: "slack:T/D", Sender: "agent", BotMsg: true,
		Timestamp: time.Now(), Verb: "message",
	}); err != nil {
		t.Fatalf("append the bot row: %v", err)
	}
	jids, err = s.ChatJIDs(ctx)
	if err != nil {
		t.Fatalf("read the chat list: %v", err)
	}
	if len(jids) != 2 {
		t.Errorf("the chat list is %v, want both chats: the open is unconditional", jids)
	}
}

func TestTopicsFiltersBySenderBeforeTheCap(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	base := time.Now().Add(-time.Hour)
	put := func(i int, m core.Message) {
		m.ChatJID, m.Timestamp = "web:atlas", base.Add(time.Duration(i)*time.Second)
		if err := PutMessage(s, m); err != nil {
			t.Fatal(err)
		}
	}
	put(0, core.Message{ID: "mine", Sender: "alice", Content: "my first", Topic: "t-alice"})
	put(1, core.Message{ID: "mine-bot", Content: "reply", Topic: "t-alice", BotMsg: true})
	for i := range maxTopics + 5 {
		put(2+i, core.Message{ID: fmt.Sprintf("g%d", i), Sender: "anon:1", Content: "guest", Topic: fmt.Sprintf("t-guest-%d", i)})
	}
	put(200, core.Message{ID: "bot-only", Content: "alone", Topic: "t-bot", BotMsg: true, Sender: "alice"})

	got, err := Topics(s, "atlas", []string{"alice"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "t-alice" || got[0].Preview != "my first" || got[0].MessageCount != 2 {
		t.Fatalf("alice's topics = %+v, want only t-alice", got)
	}
	all, err := Topics(s, "atlas", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != maxTopics {
		t.Fatalf("unfiltered topics = %d, want the cap %d", len(all), maxTopics)
	}
}

func TestTopicsAcceptsEverySpellingOfTheSender(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now().Add(-time.Hour)
	for i, m := range []core.Message{
		{ID: "a", Sender: "google:alice", Content: "new spelling", Topic: "t-new"},
		{ID: "b", Sender: "user:google:alice", Content: "old spelling", Topic: "t-old"},
		{ID: "c", Sender: "google:bob", Content: "someone else", Topic: "t-bob"},
	} {
		m.ChatJID, m.Timestamp = "web:atlas", now.Add(time.Duration(i)*time.Second)
		if err := PutMessage(s, m); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Topics(s, "atlas", []string{"google:alice", "user:google:alice"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("topics = %+v, want t-new and t-old", got)
	}
}

// A page that ends inside a run of messages sharing one instant continues
// with the rest of the run: the cursor is the message's position, not its
// instant.
func TestMessagesByThreadCursorKeepsTiedMessages(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for i := range 5 {
		m := core.Message{ID: fmt.Sprintf("tie%d", i), ChatJID: "web:atlas", Topic: "t", Sender: "a", Content: "x", Timestamp: at}
		if err := PutMessage(s, m); err != nil {
			t.Fatal(err)
		}
	}
	first, err := MessagesByThread(s, "web:atlas", "t", time.Now(), 3)
	if err != nil || len(first) != 3 {
		t.Fatalf("first page = %d, %v", len(first), err)
	}
	rest, err := MessagesByThreadCursor(s, "web:atlas", "t", MessageCursor(first[len(first)-1]), 3)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range append(first, rest...) {
		seen[m.ID] = true
	}
	if len(rest) != 2 || len(seen) != 5 {
		t.Fatalf("second page = %d, together %d distinct; want 2 and 5", len(rest), len(seen))
	}
}
