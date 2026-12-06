package routd

import (
	"fmt"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestProgress_ReminderCountsParentCalls(t *testing.T) {
	db, srv := newProgressTurn(t, &recChannel{}, "")
	if err := turns.SetTurnAddressed(db.Store, "t1", false); err != nil {
		t.Fatal(err)
	}
	send := func(id, agent, event string) ipc.TurnStatusAck {
		t.Helper()
		raw := fmt.Sprintf(`{"hook_event_name":%q,"tool_name":"Read","session_id":"s","tool_use_id":%q,"agent_id":%q,"tool_input":{},"tool_response":{"success":false}}`, event, id, agent)
		ack, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1", Source: "claude", Snapshot: []byte(raw)})
		if err != nil {
			t.Fatal(err)
		}
		return ack
	}
	for i := 0; i < 7; i++ {
		if send(fmt.Sprint(i), "", "PostToolUse").Remind {
			t.Fatal("early reminder")
		}
	}
	if send("0", "", "PostToolUse").Remind || send("child", "child", "PostToolUse").Remind {
		t.Fatal("duplicate or child counted")
	}
	if !send("8", "", "PostToolUseFailure").Remind {
		t.Fatal("eighth completion did not remind")
	}
	if send("9", "", "PostToolUse").Remind {
		t.Fatal("repeated reminder")
	}
	if len(statusRows(t, db, progressJID)) != 0 {
		t.Fatal("silent turn published")
	}
}

func TestProgress_ReminderRetainsTurnStateAndSuppressesClearedChecklist(t *testing.T) {
	db, srv := newProgressTurn(t, &recChannel{}, "")
	for i := 0; i < 7; i++ {
		raw := fmt.Sprintf(`{"hook_event_name":"PostToolUse","tool_name":"Read","session_id":"s","tool_use_id":%q,"tool_input":{}}`, fmt.Sprint(i))
		ack, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1", Source: "claude", Snapshot: []byte(raw)})
		if err != nil || ack.Remind {
			t.Fatalf("call %d: %+v %v", i, ack, err)
		}
	}
	if _, err := srv.submitStatus(snapshot("list", "milestone")); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.submitStatus(snapshot("clear")); err != nil {
		t.Fatal(err)
	}
	raw := `{"hook_event_name":"PostToolUse","tool_name":"Read","session_id":"s","tool_use_id":"8","tool_input":{}}`
	ack, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1", Source: "claude", Snapshot: []byte(raw)})
	if err != nil || ack.Remind || ack.ReminderAfterMS != nil {
		t.Fatalf("cleared checklist: %+v %v", ack, err)
	}
	if _, err := turns.OpenTurnContext(db.Store, "t2", "demo", "", progressJID, "u1", "", nil); err != nil {
		t.Fatal(err)
	}
	ack, err = srv.submitStatus(ipc.TurnStatus{TurnID: "t2"})
	if err != nil || ack.Remind || ack.ReminderAfterMS == nil {
		t.Fatalf("new turn: %+v %v", ack, err)
	}
}

func TestProgress_ReminderSurvivesFallbackEditFailure(t *testing.T) {
	dl := &recChannel{}
	db := memDB(t)
	seedTurn(t, db, "t1", map[string]string{"folder": "demo", "chat_jid": progressJID, "state": "running", "started_at": core.TS(time.Now().Add(-4 * time.Minute)), "addressed": "1"})
	srv := NewServer(db, nil, dl, nil, 0, "")
	if _, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1", Text: "first"}); err != nil {
		t.Fatal(err)
	}
	srv.turnEngine().ExpireProgress("t1")
	dl.editErr = errSend
	if _, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1", Text: "second"}); err == nil {
		t.Fatal("expected edit error")
	}
	ack, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1"})
	if err != nil || !ack.Remind {
		t.Fatalf("reminder lost: %+v %v", ack, err)
	}
}

func TestProgress_ExpiredTurnDropsStatusAndReminder(t *testing.T) {
	dl := &recChannel{}
	db, srv := newProgressTurn(t, dl, "")
	if err := turns.SetTurnState(db.Store, "t1", schema.TurnExpired); err != nil {
		t.Fatal(err)
	}
	ack, err := srv.submitStatus(ipc.TurnStatus{TurnID: "t1", Text: "late"})
	if err != nil || ack.Remind || len(dl.sends) != 0 {
		t.Fatalf("expired callback: %+v %v sends=%+v", ack, err, dl.sends)
	}
}
