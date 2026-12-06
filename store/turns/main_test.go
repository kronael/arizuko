package turns

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/storetest"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

func openTurnEntities(t *testing.T) *store.Store {
	t.Helper()
	s, _ := openTurnRaw(t)
	return s
}

func openTurnRaw(t *testing.T) (*store.Store, objstore.Store) {
	t.Helper()
	s, raw := storetest.OpenRaw(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	return s, raw
}

func putInput(t *testing.T, s *store.Store, jid, id string, at time.Time, bot bool) core.Message {
	t.Helper()
	m := core.Message{ID: id, ChatJID: jid, Sender: "u", Content: "q", Timestamp: at, BotMsg: bot}
	if err := messages.PutMessage(s, m); err != nil {
		t.Fatal(err)
	}
	return m
}
