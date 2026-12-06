package tests

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	routdv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/tests/testutils"
)

func TestFeature_AgentDispatch(t *testing.T) {
	t.Run("spawn-persisted", func(t *testing.T) {
		f := bootFederation(t)
		if err := groups.PutGroupRow(f.routdDB.Store, core.Group{Folder: "demo"}); err != nil {
			t.Fatal(err)
		}
		if _, err := routes.PutRouteRow(f.routdDB.Store, core.Route{Match: "", Target: "demo"}); err != nil {
			t.Fatal(err)
		}
		in := routdv1.Message{ID: "feat.spawn.1", ChatJID: "slack:T/C/U", Sender: "u1", Content: "go", Verb: "message"}
		if rec := postBearer(t, f.routdTS.URL, "POST", "/v1/messages", f.authd.mintAdapter(t, "slakd"), "", in); rec.StatusCode != 200 {
			t.Fatalf("ingest status=%d", rec.StatusCode)
		}
		waitForSpawn(t, f.runedDB, 5*time.Second)
	})

	t.Run("model-override", func(t *testing.T) {
		s := testutils.NewRoutdStore(t)
		if err := groups.PutGroupRow(s, core.Group{Folder: "corp/eng"}); err != nil {
			t.Fatal(err)
		}
		if err := groups.SetGroupSettings(s, "corp/eng", map[string]json.RawMessage{"harness": []byte(`{"backend":"claude","model":"claude-haiku"}`)}); err != nil {
			t.Fatal(err)
		}
		g, ok := groups.GroupByFolder(s, "corp/eng")
		if !ok || string(g.Harness) != `{"backend":"claude","model":"claude-haiku"}` {
			t.Fatalf("group model = %q (ok=%v), want claude-haiku", g.Harness, ok)
		}
	})

	t.Run("context-mode", func(t *testing.T) {
		s, _ := openSharedDB(t)
		now := time.Now()
		if err := tasks.CreateTask(s, core.Task{
			ID: "ctx-1", Owner: "main", ChatJID: "tg:1", Prompt: "p",
			Status: "active", Created: now, ContextMode: "isolated",
		}); err != nil {
			t.Fatal(err)
		}
		got, ok := tasks.GetTask(s, "ctx-1")
		if !ok || got.ContextMode != "isolated" {
			t.Fatalf("task context mode = %q (ok=%v), want isolated", got.ContextMode, ok)
		}
	})

	t.Run("observe-window", func(t *testing.T) {
		s := testutils.NewRoutdStore(t)
		if err := groups.PutGroupRow(s, core.Group{Folder: "w"}); err != nil {
			t.Fatal(err)
		}
		if err := groups.SetGroupObserveWindow(s, "w", 5, 200); err != nil {
			t.Fatal(err)
		}
		if m, c, err := groups.GroupObserveWindow(s, "w"); err != nil || m != 5 || c != 200 {
			t.Fatalf("window = %d,%d, %v; want 5,200", m, c, err)
		}
	})
}
