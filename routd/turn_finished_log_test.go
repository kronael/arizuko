package routd

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

// A bound turn that carries a due time refuses the chat's direct dispatch: the
// one log line of that pass is a WARN naming the refusal.
func TestTurnFinishedNamesARefusedBinding(t *testing.T) {
	db := memDB(t)
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Match: "platform=telegram", Target: "demo"}})
	l := NewLoop(db, newGateRunner(), LoopConfig{})
	l.StopQueue()
	at := time.Now().Add(-time.Minute)
	putRowAt(t, db, &at, "telegram:1", "m1", "telegram:u1", "a question")
	if err := db.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.TurnContexts,
		Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "m1"},
		Attrs: map[string]string{schema.AttrTurnState: schema.TurnRunning, "attempt_id": "a1",
			schema.AttrTurnFolder: "demo", "chat_jid": "telegram:1",
			"next_attempt_at": core.TS(time.Now().Add(time.Hour))}}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prior)

	if err := l.processGroupMessages("telegram:1"); err != nil {
		t.Fatal(err)
	}

	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="turn finished"`) {
			for _, want := range []string{"level=WARN", "outcome=deferred", `err="turn is deferred"`} {
				if !strings.Contains(line, want) {
					t.Errorf("line %q lacks %s", line, want)
				}
			}
			return
		}
	}
	t.Fatalf("no turn finished line in %q", logs.String())
}
