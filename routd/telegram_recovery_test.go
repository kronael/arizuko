package routd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/chanreg"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestMCPMissingTelegramReplyTargetRecovery(t *testing.T) {
	for _, recovery := range []string{"earlier reply", "same chat send", "queued transient"} {
		t.Run(recovery, func(t *testing.T) {
			db := memDB(t)
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
			const jid = "telegram:555"
			if _, err := turns.OpenTurnContext(db.Store, "turn", "demo", "", jid, "human", "", nil); err != nil {
				t.Fatal(err)
			}
			if err := turns.SetTurnAddressed(db.Store, "turn", true); err != nil {
				t.Fatal(err)
			}
			var requests []chanlib.SendRequest
			var mu sync.Mutex
			sent := func() []chanlib.SendRequest {
				mu.Lock()
				defer mu.Unlock()
				return append([]chanlib.SendRequest(nil), requests...)
			}
			adapter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req chanlib.SendRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				mu.Lock()
				requests = append(requests, req)
				mu.Unlock()
				if req.ChatJID != jid {
					t.Error("recovery changed the chat", req.ChatJID)
				}
				if req.ReplyTo == "999" {
					if recovery == "queued transient" {
						w.WriteHeader(500)
					} else {
						w.WriteHeader(400)
					}
					if err := json.NewEncoder(w).Encode(map[string]string{"error": "Bad Request: message to be replied not found"}); err != nil {
						t.Error(err)
					}
					return
				}
				if err := json.NewEncoder(w).Encode(map[string]string{"id": "42"}); err != nil {
					t.Error(err)
				}
			}))
			defer adapter.Close()
			reg := chanreg.New()
			if _, err := reg.Register("telegram", adapter.URL, []string{"telegram:"}, map[string]bool{"send_text": true}); err != nil {
				t.Fatal(err)
			}
			srv := NewServer(db, nil, NewChannels(reg, nil, nil), nil, 0, "")
			dir := t.TempDir()
			stop, err := srv.ServeTurnMCP(turnMCP{folder: "demo", chatJID: jid, turnID: "turn"}, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			_, errText := callToolOverSock(t, groupfolder.IpcSocket(dir), "reply", map[string]any{"chatJid": jid, "text": "answer", "replyToId": "999"})
			if !strings.Contains(errText, "message to be replied not found") {
				t.Fatal("MCP lost Telegram's reason", errText)
			}
			tc, _ := turns.TurnContextOf(db.Store, "turn")
			delivered, err := turn.Delivered(db.Store, tc)
			if err != nil {
				t.Fatal(err)
			}
			owed, err := db.Obj().Query(t.Context(), objstore.Query{Entity: schema.MessageDelivery, Partition: core.MessageStatusPending})
			if err != nil {
				t.Fatal(err)
			}
			pending := len(owed)
			if recovery == "queued transient" {
				if !strings.Contains(errText, "Retry scheduled") || !strings.Contains(errText, "do not send it again") || !delivered || pending != 1 || len(sent()) != 1 {
					t.Fatalf("router-owned retry lost: error=%q delivered=%v pending=%d requests=%+v", errText, delivered, pending, sent())
				}
				return
			}
			if !strings.Contains(errText, "Automatic retries stopped") || delivered || pending != 0 {
				t.Fatalf("failed reply falsely satisfied turn: error=%q delivered=%v pending=%d", errText, delivered, pending)
			}
			tool := "reply"
			args := map[string]any{"chatJid": jid, "text": "answer", "replyToId": "55"}
			if recovery == "same chat send" {
				tool = "send"
				delete(args, "replyToId")
			}
			if _, msg := callToolOverSock(t, groupfolder.IpcSocket(dir), tool, args); msg != "" {
				t.Fatal(msg)
			}
			delivered, err = turn.Delivered(db.Store, tc)
			if err != nil || !delivered || len(sent()) != 2 {
				t.Fatalf("recovery did not complete once: delivered=%v requests=%+v err=%v", delivered, sent(), err)
			}
			wantReply := "55"
			if tool == "send" {
				wantReply = ""
			}
			if sent()[1].ReplyTo != wantReply {
				t.Fatal("recovery target changed", sent()[1])
			}
			pendingRows, err := feeds.PendingOutbound(t.Context(), db.Store, time.Now().Add(time.Hour), 50)
			if err != nil || len(pendingRows) != 0 {
				t.Fatalf("permanent failure queued duplicate retry: %+v %v", pendingRows, err)
			}
		})
	}
}
