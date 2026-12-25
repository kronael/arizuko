package routd

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
)

// TestReplyExcerptReadsBack: reply_to_text / reply_to_sender were written by
// PutMessage and never read by msgReadCols, so every <reply-to> rendered
// sender="unknown" with no body — 2520 of 2520 in the live transcripts of
// three instances on 2026-09-05, including the 80 rows teled had filled.
func TestReplyExcerptReadsBack(t *testing.T) {
	db := memDB(t)
	if err := db.PutMessage(core.Message{
		ID: "m1", ChatJID: "telegram:user/1", Sender: "telegram:user/1", Content: "fine.",
		Timestamp: time.Now().UTC(), ReplyToID: "p9", ReplyToText: "how are you?", ReplyToSender: "Bot",
	}); err != nil {
		t.Fatal(err)
	}
	msgs, err := messages.MessagesSince(db.Store, "telegram:user/1", time.Time{})
	if err != nil || len(msgs) != 1 {
		t.Fatalf("msgs=%v err=%v", msgs, err)
	}
	if msgs[0].ReplyToText != "how are you?" || msgs[0].ReplyToSender != "Bot" {
		t.Fatalf("excerpt not read back: %+v", msgs[0])
	}
}

// TestIngestFillsReplyExcerptFromStoredParent: on sloth 1966 of 2069 replies
// named a parent routd already stored. Ingest takes the sender from that row and
// a bounded excerpt where the adapter sent none, and still promotes a reply to a
// bot row to verb=mention.
func TestIngestFillsReplyExcerptFromStoredParent(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	h := srv.Handler()
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	doJSON(t, h, "PUT", "/v1/routes", "", map[string]any{"routes": []apiv1.Route{{Match: "platform=discord", Target: "demo"}}})
	const jid = "discord:g/c1"
	now := time.Now().UTC()
	long := strings.Repeat("x", replyExcerptChars) + "TAIL"
	_ = db.PutMessage(core.Message{ID: "human", ChatJID: jid, Sender: "discord:user/1", Name: "Alice",
		Content: long, Timestamp: now})
	_ = db.PutMessage(core.Message{ID: "mcp-1", PlatformID: "bot-pid", ChatJID: jid, Sender: "demo",
		Content: "answer", Timestamp: now, BotMsg: true})

	stored := func(id string) (text, sender, verb string) {
		t.Helper()
		m := msgByID(t, db, jid, id)
		return m.ReplyToText, m.ReplyToSender, m.Verb
	}
	post := func(id, replyTo, text string) {
		t.Helper()
		in := apiv1.Message{ID: id, ChatJID: jid, Sender: "discord:user/2", Content: "reply",
			Verb: "message", ReplyTo: replyTo, ReplyToText: text}
		if rec := doJSON(t, h, "POST", "/v1/messages", "", in); rec.Code != 200 {
			t.Fatalf("ingest %s=%d %s", id, rec.Code, rec.Body.String())
		}
		appendAccepted(t, srv, jid)
	}

	post("r1", "human", "")
	if text, sender, verb := stored("r1"); text != long[:replyExcerptChars] || sender != "Alice" || verb != "message" {
		t.Fatalf("human parent: text=%q sender=%q verb=%q", text, sender, verb)
	}
	post("r2", "bot-pid", "")
	if text, sender, verb := stored("r2"); text != "answer" || sender != "demo" || verb != "mention" {
		t.Fatalf("bot parent by platform_id: text=%q sender=%q verb=%q", text, sender, verb)
	}
	post("r3", "human", "adapter excerpt")
	if text, sender, _ := stored("r3"); text != "adapter excerpt" || sender != "Alice" {
		t.Fatalf("adapter excerpt overwritten: text=%q sender=%q", text, sender)
	}
	post("r4", "never-stored", "")
	if text, sender, _ := stored("r4"); text != "" || sender != "" {
		t.Fatalf("unknown parent invented an excerpt: text=%q sender=%q", text, sender)
	}
}

// A Discord reply stays on the surface the person typed it on, and its row names
// the parent's surface only when the two differ. The thread's own starter message
// is not a crossing. A reaction carries no surface, so it takes the parent's.
func TestDiscordReplyKeepsItsSurface(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	h := srv.Handler()
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	doJSON(t, h, "PUT", "/v1/routes", "", map[string]any{"routes": []apiv1.Route{{Match: "platform=discord", Target: "demo"}}})
	const jid = "discord:g/c1"
	now := time.Now().UTC()
	_ = db.PutMessage(core.Message{ID: "in-thread", ChatJID: jid, Sender: "discord:user/1", Content: "a", Timestamp: now, Topic: "th-7"})
	_ = db.PutMessage(core.Message{ID: "at-root", ChatJID: jid, Sender: "discord:user/1", Content: "b", Timestamp: now})

	for _, c := range []struct{ id, verb, topic, replyTo, parentThread, wantTopic string }{
		{"root-to-thread", "message", "", "in-thread", "th-7", ""},
		{"root-to-thread-mention", "mention", "", "in-thread", "th-7", ""},
		{"thread-to-root", "message", "th-7", "at-root", core.RootThread, "th-7"},
		{"thread-to-unstored", "message", "th-7", "gone", "th-9", "th-7"},
		{"thread-to-thread", "message", "th-7", "in-thread", "", "th-7"},
		{"reaction", "like", "", "in-thread", "", "th-7"},
	} {
		in := apiv1.Message{ID: c.id, ChatJID: jid, Sender: "discord:user/2", Content: "r",
			Verb: c.verb, Topic: c.topic, ReplyTo: c.replyTo, ReplyToThread: c.parentThread}
		if rec := doJSON(t, h, "POST", "/v1/messages", "", in); rec.Code != 200 {
			t.Fatalf("ingest %s=%d %s", c.id, rec.Code, rec.Body.String())
		}
		appendAccepted(t, srv, jid)
		if m := msgByID(t, db, jid, c.id); m.Topic != c.wantTopic || m.ReplyToThread != c.parentThread {
			t.Errorf("%s: topic=%q reply_to_thread=%q, want %q and %q", c.id, m.Topic, m.ReplyToThread, c.wantTopic, c.parentThread)
		}
	}
}

func TestTruncateKeepsRunesWhole(t *testing.T) {
	got := truncate("aé", 2)
	if got != "a" || !utf8.ValidString(got) {
		t.Fatalf("truncate cut inside a rune: %q", got)
	}
	if got := truncate("abc", 3); got != "abc" {
		t.Fatalf("truncate shortened a fitting string: %q", got)
	}
}

// Bare and chat-prefixed bot references inherit the excerpt and topic as mentions.
func TestPrefixedReferenceResolvesABotRow(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	h := srv.Handler()
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "nemo"})
	doJSON(t, h, "PUT", "/v1/routes", "", map[string]any{
		"routes": []apiv1.Route{{Match: "platform=telegram", Target: "nemo"}}})
	const jid = "telegram:group/5229089286"

	_ = db.PutMessage(core.Message{ID: "out-abc", PlatformID: "4242", ChatJID: jid,
		Sender: "nemo", Content: "the bot said this", BotMsg: true,
		Timestamp: time.Now().UTC(), Topic: "bot-topic"})

	for _, verb := range []string{"message", "like"} {
		for _, ref := range []string{"4242", jid + "/4242"} {
			in := apiv1.Message{
				ID: verb + "-" + ref, ChatJID: jid, Sender: "telegram:user/1112184352",
				Content: "👍", Verb: verb, ReplyTo: ref,
			}
			if rec := doJSON(t, h, "POST", "/v1/messages", "", in); rec.Code != 200 {
				t.Fatalf("ingest %q = %d %s", ref, rec.Code, rec.Body.String())
			}
			appendAccepted(t, srv, jid)
			m := msgByID(t, db, jid, verb+"-"+ref)
			if m.ReplyToText != "the bot said this" {
				t.Errorf("reference %q: excerpt = %q, want the bot's own text", ref, m.ReplyToText)
			}
			if m.Topic != "bot-topic" || m.ReplyToSender != "nemo" {
				t.Errorf("reference %q: topic=%q sender=%q", ref, m.Topic, m.ReplyToSender)
			}
			if m.Verb != "mention" {
				t.Errorf("reference %q: verb = %q, want mention — a reaction on a bot "+
					"message is addressed to the bot", ref, m.Verb)
			}
		}
	}
	if _, ok := messages.MessageByID(db.Store, "telegram:group/other", jid+"/4242"); ok {
		t.Fatal("reference resolved a parent from another chat")
	}
	if _, ok := messages.MessageByID(db.Store, jid, "telegram:group/other/4242"); ok {
		t.Fatal("foreign chat prefix resolved the local platform id")
	}
	if err := db.PutMessage(core.Message{ID: jid + "/4242", ChatJID: jid,
		Content: "own id wins", Timestamp: time.Now().UTC().Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if m, ok := messages.MessageByID(db.Store, jid, jid+"/4242"); !ok || m.Content != "own id wins" {
		t.Fatalf("own id did not take precedence: %+v, found=%v", m, ok)
	}
}
