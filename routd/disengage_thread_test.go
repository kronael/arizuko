package routd

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

func TestDisengageStopsImplicitThreadMentions(t *testing.T) {
	for _, clearTopic := range []string{"thread", ""} {
		t.Run(clearTopic, func(t *testing.T) {
			db := memDB(t)
			const jid = "slack:T/C"
			srv := NewServer(db, nil, nil, nil, time.Hour, "")
			if err := db.PutMessage(core.Message{ID: "bot", ChatJID: jid, Topic: "thread", BotMsg: true, Timestamp: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := db.PutMessage(core.Message{ID: "thread", ChatJID: jid, Topic: "thread", BotMsg: true, Timestamp: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := srv.buildStoreFns(turnMCP{}).SetEngagement(jid, clearTopic, "eng", time.Time{}); err != nil {
				t.Fatal(err)
			}
			for _, test := range []struct{ id, verb, replyTo, want string }{
				{"plain", "message", "", "message"},
				{"root-ref", "message", "thread", "message"},
				{"reaction", "like", "thread", "mention"},
				{"explicit", "mention", "", "mention"},
				{"direct", "message", "bot", "mention"},
			} {
				rec := doJSON(t, srv.Handler(), "POST", "/v1/messages", "", chanlib.InboundMsg{ID: test.id, ChatJID: jid, Sender: "user", Content: "text", Topic: "thread", Verb: test.verb, ReplyTo: test.replyTo, IsGroup: true})
				if rec.Code != 200 {
					t.Fatalf("ingress status: %d %s", rec.Code, rec.Body.String())
				}
				appendAccepted(t, srv, jid)
				seen, ok := messages.MessageByID(db.Store, jid, test.id)
				if !ok || seen.Verb != test.want {
					t.Fatalf("%s verb=%q want %q", test.id, seen.Verb, test.want)
				}
			}
			if err := db.SetEngagement(jid, "thread", "eng", time.Hour); err != nil {
				t.Fatal(err)
			}
			rec := doJSON(t, srv.Handler(), "POST", "/v1/messages", "", chanlib.InboundMsg{ID: "fresh", ChatJID: jid, Sender: "user", Content: "follow-up", Topic: "thread", Verb: "message", IsGroup: true})
			if rec.Code != 200 {
				t.Fatal(rec.Body.String())
			}
			appendAccepted(t, srv, jid)
			if seen, ok := messages.MessageByID(db.Store, jid, "fresh"); !ok || seen.Verb != "mention" {
				t.Fatalf("fresh engagement lost implicit follow-up: %+v", seen)
			}
		})
	}
}

func TestRootEngagementDoesNotReachAThread(t *testing.T) {
	for _, route := range []string{"", "observe"} {
		t.Run(route, func(t *testing.T) {
			db, loop := targetLoop(t)
			const jid = "slack:T/C"
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "eng"}); err != nil {
				t.Fatal(err)
			}
			if route == "observe" {
				doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + jid, Target: "eng?observe"}})
			}
			if err := db.SetEngagement(jid, "", "eng", time.Hour); err != nil {
				t.Fatal(err)
			}
			if err := db.SetEngagement(jid, "thread", "eng", -time.Second); err != nil {
				t.Fatal(err)
			}
			result := loop.resolve(jid, core.Message{ChatJID: jid, Topic: "thread", Verb: "message"})
			other := loop.resolve(jid, core.Message{ChatJID: jid, Topic: "other", Verb: "message"})
			for _, got := range []resolution{result, other} {
				if got.ok {
					t.Fatalf("a thread took the channel window: %+v", got)
				}
				if route == "observe" && got.Observe != "eng" {
					t.Fatalf("observe route lost: %+v", got)
				}
			}
			root := loop.resolve(jid, core.Message{ChatJID: jid, Verb: "message"})
			if !root.ok || root.Folder != "eng" {
				t.Fatalf("thread clear closed the channel window: %+v", root)
			}
		})
	}
}

// A delivery opens the window of the topic it lands in, except a thread that a
// person started: the agent follows plain messages only in its own threads.
func TestDeliveryRenewsOnlyThreadsTheAgentStarted(t *testing.T) {
	const jid = "slack:T/C"
	const pr = "github:o/r/pr/5"
	for _, c := range []struct {
		name, jid, topic, trigger, tool, replyTo string
		window                                   bool
		lands                                    string
		engaged                                  bool
	}{
		{name: "a reply at the channel root opens a thread",
			jid: jid, trigger: "ask", tool: "reply", lands: "ask", engaged: true},
		{name: "a mention in a person's thread",
			jid: jid, topic: "human", trigger: "in-human", tool: "reply", lands: "human"},
		{name: "a root turn quoting a person's thread",
			jid: jid, trigger: "ask", tool: "reply", replyTo: "in-human", lands: "human"},
		{name: "a thread the bot started",
			jid: jid, topic: "bot", trigger: "in-bot", tool: "reply", lands: "bot", engaged: true},
		{name: "a person's thread that holds a window",
			jid: jid, topic: "human", trigger: "in-human", tool: "reply", window: true,
			lands: "human", engaged: true},
		{name: "a reply on a pull request",
			jid: pr, topic: pr, trigger: "gh-c1", tool: "reply", replyTo: "gh-c1", lands: pr, engaged: true},
		{name: "a send on a pull request",
			jid: pr, topic: pr, trigger: "gh-c1", tool: "send", lands: pr, engaged: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, loop := targetLoop(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "eng"}); err != nil {
				t.Fatal(err)
			}
			doSetRoutes(t, db, []core.Route{{Match: "chat_jid=" + c.jid, Target: "eng?observe"}})
			if err := chats.SetChatIsGroup(db.Store, c.jid, true); err != nil {
				t.Fatal(err)
			}
			for _, m := range []core.Message{
				{ID: "ask", Content: "check staging"},
				{ID: "human", Content: "release plan"},
				{ID: "in-human", Topic: "human", Content: "who owns it?"},
				{ID: "bot", Content: "nightly report", BotMsg: true},
				{ID: "in-bot", Topic: "bot", Content: "why?"},
			} {
				m.ChatJID, m.Sender, m.Timestamp = c.jid, "u", time.Now()
				if err := db.PutMessage(m); err != nil {
					t.Fatal(err)
				}
			}
			if c.window {
				if err := db.SetEngagement(c.jid, c.topic, "eng", time.Hour); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := turns.OpenTurnContext(db.Store, "turn", "eng", c.topic, c.jid, "u", "", nil); err != nil {
				t.Fatal(err)
			}
			if err := turns.SetTurnTriggerMsg(db.Store, "turn", c.trigger); err != nil {
				t.Fatal(err)
			}
			if err := chats.SetLastReply(db.Store, c.jid, c.topic, c.trigger, "eng"); err != nil {
				t.Fatal(err)
			}
			srv := NewServer(db, nil, &recChannel{}, nil, time.Hour, "")
			ipcDir := filepath.Join(t.TempDir(), "ipc")
			stop, err := srv.ServeTurnMCP(turnMCP{folder: "eng", topic: c.topic, chatJID: c.jid, turnID: "turn", trigger: "u"}, ipcDir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stop)
			args := map[string]any{"chatJid": c.jid, "text": "done"}
			if c.replyTo != "" {
				args["replyToId"] = c.replyTo
			}
			if _, errText := callToolOverSock(t, groupfolder.IpcSocket(ipcDir), c.tool, args); errText != "" {
				t.Fatal(errText)
			}

			next := loop.resolve(c.jid, core.Message{ChatJID: c.jid, Topic: c.lands, Verb: "message"})
			if next.ok != c.engaged {
				t.Errorf("plain message in %q starts a turn = %v, want %v", c.lands, next.ok, c.engaged)
			}
			if _, live := db.Engaged(c.jid, ""); live {
				t.Error("a delivery into a topic opened the channel window")
			}
		})
	}
}
