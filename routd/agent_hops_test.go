package routd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

// TestAgentHopsBound pins BUGS L807: live sloth and sloth/trading started turns
// in each other for 80 minutes because no row recorded its distance from a
// person. A person asks a, a sends to b; b can answer but cannot start a turn
// in a (the loop) or in c (a chain). A scheduled task's input is 0 hops, and a
// replayed turn counts the hops of its saved input.
func TestAgentHopsBound(t *testing.T) {
	db, srv, _ := newTestRoutd(t)
	for _, folder := range []string{"a", "b", "c"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=telegram:group/1", Target: "a"}})
	plan := map[string][]string{"a": {"b"}, "b": {"a", "c"}}
	sent := map[string]error{}
	srv.loop.runner = runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		folder := string(req.Folder)
		put := srv.buildStoreFns(turnMCP{folder: folder, turnID: req.TurnID}).PutMessage
		for _, target := range plan[folder] {
			_, err := messages.PostGroup(put, target, "work for "+target, folder)
			sent[folder+">"+target] = err
		}
		return runedv1.RunOutcome{RunID: "r", Outcome: runedv1.OutcomeOK}, nil
	})

	if err := db.PutMessage(core.Message{ID: "human", ChatJID: "telegram:group/1", Sender: "telegram:user/2",
		Content: "ask b", Timestamp: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.loop.processGroupMessages("telegram:group/1"); err != nil {
		t.Fatal(err)
	}
	if err := sent["a>b"]; err != nil {
		t.Fatalf("person -> a -> b refused: %v", err)
	}
	inB, _ := messages.MessagesSince(db.Store, "b", time.Time{})
	if len(inB) != 1 || inB[0].Hops != 1 {
		t.Fatalf("b input = %+v, want one row at hop 1", inB)
	}
	if err := srv.loop.processGroupMessages("b"); err != nil {
		t.Fatal(err)
	}
	for _, edge := range []string{"b>a", "b>c"} {
		if err := sent[edge]; err == nil || !strings.Contains(err.Error(), "the limit is 2") {
			t.Fatalf("%s = %v, want refused at the hop limit", edge, err)
		}
	}
	for _, folder := range []string{"a", "c"} {
		msgs, _ := messages.MessagesSince(db.Store, folder, time.Time{})
		for _, m := range msgs {
			if !m.BotMsg {
				t.Fatalf("refused send still landed in %s: %+v", folder, m)
			}
		}
	}

	// The send reads the turn's saved input, the same rows a retry or a restart
	// replays, so the hop count survives both.
	keys, err := turn.MessageKeys(inB)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := turns.DeferredMessages(context.Background(), db.Store, keys)
	if err != nil || len(saved) != 1 || saved[0].Hops != 1 {
		t.Fatalf("saved input = %+v %v, want hop 1", saved, err)
	}

	// A scheduled task's prompt starts at 0 hops: its turn may send once.
	if _, err := srv.ingestMessage(apiv1.Message{ID: "sched-1", ChatJID: "a", Sender: core.ScheduledSender,
		Content: "daily", Timestamp: time.Now().Unix()}, "service:routd", ""); err != nil {
		t.Fatal(err)
	}
	delete(sent, "a>b")
	if err := srv.loop.processGroupMessages("a"); err != nil {
		t.Fatal(err)
	}
	if err, ok := sent["a>b"]; !ok || err != nil {
		t.Fatalf("scheduled a -> b = %v (ran %v), want allowed", err, ok)
	}
}

// A reply in a turn that a folder's send started answers that folder once: the
// row stands at the hop limit, so the turn it starts can send to no folder.
func TestFolderSendReplyReturnsOnceWithoutBouncing(t *testing.T) {
	db, loop, _ := recLoop(t)
	srv := NewServer(db, loop, nil, nil, 0, "")
	for _, folder := range []string{"a", "b"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=telegram:group/1", Target: "a"}})
	addACL(t, db, "folder:a", "mcp:send", "b", "allow")
	var ran []string
	loop.srv = srv
	loop.runner = runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		folder := string(req.Folder)
		ran = append(ran, folder)
		ipcDir, err := loop.folders.IpcPath(folder)
		if err != nil {
			return runedv1.RunOutcome{}, err
		}
		sock := groupfolder.IpcSocket(groupfolder.TurnIpcDir(ipcDir, req.TurnID))
		call := func(tool, jid string) (map[string]any, string) {
			return callToolOverSock(t, sock, tool, map[string]any{"chatJid": jid, "jid": jid, "text": "done"})
		}
		switch len(ran) {
		case 1:
			if _, errText := call("send", "b"); errText != "" {
				t.Errorf("a sends to b: %s", errText)
			}
		case 2:
			if res, errText := call("reply", "b"); errText != "" || res["ok"] != true {
				t.Errorf("b answers a: %v %s", res, errText)
			}
		case 3:
			if _, errText := call("send", "b"); !strings.Contains(errText, "the limit is 2") {
				t.Errorf("a sends back to b = %q, want refused at the hop limit", errText)
			}
			if _, errText := call("reply", "a"); errText == "" {
				t.Error("a's reply in the answered turn went through")
			}
		}
		return runedv1.RunOutcome{RunID: "r", Outcome: runedv1.OutcomeOK}, nil
	})

	if err := db.PutMessage(core.Message{ID: "human", ChatJID: "telegram:group/1", Sender: "telegram:user/2",
		Content: "ask b", Timestamp: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	for _, jid := range []string{"telegram:group/1", "b"} {
		if err := loop.processAndReplay(jid); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := messages.MessagesSince(db.Store, "a", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Sender != "b" || rows[0].ForwardedFrom != "" || rows[0].Hops != messages.MaxHops {
		t.Fatalf("a's input = %+v, want one answer from b at hop %d", rows, messages.MaxHops)
	}
	if err := loop.processAndReplay("a"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(ran, ",") != "a,b,a" {
		t.Fatalf("turns = %v, want a,b,a", ran)
	}
}

// A member folder hands work to a topic of its own without a grant, and that
// topic's turn is one hop from the person; another folder still needs one.
func TestFolderSendToOwnTopic(t *testing.T) {
	db, loop, _ := recLoop(t)
	srv := NewServer(db, loop, nil, nil, 0, "")
	for _, folder := range []string{"a", "b"} {
		if err := groups.PutGroupRow(db.Store, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	doSetRoutes(t, db, []core.Route{{Match: "chat_jid=telegram:group/1", Target: "a"}})
	const topic = "github:o/r/pr/42"
	var ran []string
	loop.srv = srv
	loop.runner = runnerFn(func(_ context.Context, req runedv1.RunRequest) (runedv1.RunOutcome, error) {
		ran = append(ran, string(req.Folder)+"#"+req.Topic)
		if len(ran) > 1 {
			return runedv1.RunOutcome{RunID: "r", Outcome: runedv1.OutcomeOK}, nil
		}
		ipcDir, err := loop.folders.IpcPath("a")
		if err != nil {
			return runedv1.RunOutcome{}, err
		}
		sock := groupfolder.IpcSocket(groupfolder.TurnIpcDir(ipcDir, req.TurnID))
		send := func(jid string) string {
			_, errText := callToolOverSock(t, sock, "send",
				map[string]any{"chatJid": jid, "text": "review it", "output_type": "plain"})
			return errText
		}
		if errText := send("a#" + topic); errText != "" {
			t.Errorf("a sends to its own topic: %s", errText)
		}
		if errText := send("b#" + topic); !strings.Contains(errText, "granted scope") {
			t.Errorf("a sends to b's topic without a grant = %q, want refused", errText)
		}
		return runedv1.RunOutcome{RunID: "r", Outcome: runedv1.OutcomeOK}, nil
	})

	if err := db.PutMessage(core.Message{ID: "human", ChatJID: "telegram:group/1", Sender: "telegram:user/2",
		Content: "hand it over", Timestamp: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := loop.processAndReplay("telegram:group/1"); err != nil {
		t.Fatal(err)
	}
	rows, err := messages.MessagesSince(db.Store, "a", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Topic != topic || rows[0].Hops != 1 {
		t.Fatalf("a's input = %+v, want one row in topic %s at hop 1", rows, topic)
	}
	if err := loop.processAndReplay("a"); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 2 || ran[1] != "a#"+topic {
		t.Fatalf("turns = %v, want the second in a#%s", ran, topic)
	}
}
