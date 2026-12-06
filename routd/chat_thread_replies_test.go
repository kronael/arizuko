package routd

import (
	"context"
	"errors"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/routd/turn"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

func TestChatThreadRepliesAreIndependentWithinFolder(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteEntities(context.Background(), nil, objstore.Write{Op: objstore.Merge, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "demo"}, Attrs: map[string]string{"config": `{"thread_replies":0}`}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		jid, turn string
		on        bool
	}{
		{"discord:g/a", "one", false}, {"discord:g/b", "two", true},
	} {
		if err := chats.SetChatIsGroup(db.Store, tc.jid, true); err != nil {
			t.Fatal(err)
		}
		var ws store.WriteSet
		if err := chats.SetChatThreadRepliesInto(db.Store, &ws, tc.jid, &tc.on); err != nil {
			t.Fatal(err)
		}
		if err := db.Apply(context.Background(), &ws); err != nil {
			t.Fatal(err)
		}
		threadTurn(t, db, tc.turn, "demo", tc.jid, "trigger")
		current, _ := turns.TurnContextOf(db.Store, tc.turn)
		place, err := turn.PlaceDelivery(db.Store, current, tc.jid, "", true)
		if err != nil {
			t.Fatal(err)
		}
		if (place.ThreadRoot != "") != tc.on {
			t.Fatalf("%s placement = %+v", tc.jid, place)
		}
	}
}

type chatQueryFailure struct{ objstore.Store }

func (s chatQueryFailure) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.Chats {
		return nil, errors.New("chat read failed")
	}
	return s.Store.Query(ctx, q)
}

func TestChatThreadRepliesReadFailureAndExistingTopic(t *testing.T) {
	db, srv := newProgressTurn(t, &recChannel{canThread: true}, "")
	tc, _ := turns.TurnContextOf(db.Store, "t1")
	if err := db.WriteEntities(context.Background(), nil, objstore.Write{Op: objstore.Merge, Entity: schema.Chats, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: progressJID}, Attrs: map[string]string{"thread_replies": "invalid"}}); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []objstore.Store{db.raw(), chatQueryFailure{db.raw()}} {
		db.setRaw(broken)
		if _, err := turn.PlaceDelivery(db.Store, tc, progressJID, "", true); err == nil {
			t.Fatal("unreadable preference accepted")
		}
		if err := srv.mcpSubmitStatus("t1", "progress"); err == nil {
			t.Fatal("progress accepted unreadable preference")
		}
		existing := tc
		existing.Topic = "existing"
		place, err := turn.PlaceDelivery(db.Store, existing, progressJID, "", true)
		if err != nil || place.ThreadID != "existing" {
			t.Fatalf("existing topic = %+v, %v", place, err)
		}
	}
}
