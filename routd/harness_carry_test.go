package routd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/runed"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	runedtest "github.com/kronael/arizuko/runed/testutil"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
)

func TestHarnessCarry(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	cfg := &core.Config{Name: "test", Timezone: "UTC", ProjectRoot: root, HostAppDir: filepath.Join(root, "app"), GroupsDir: filepath.Join(root, "groups"), IpcDir: filepath.Join(root, "ipc"), WebDir: filepath.Join(root, "web")}
	for _, dir := range []string{"ant/output-styles", "ant/skills/migrate"} {
		if err := os.MkdirAll(filepath.Join(cfg.HostAppDir, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	db := memDB(t)
	manifest, skills, err := container.InstallPackage(root, "../ant", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PutInstalledPackage(InstalledPackage{Name: manifest.Name, Source: "ant", Revision: "release", Manifest: map[string][]string{"skill": skills}}); err != nil {
		t.Fatal(err)
	}
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	const harness = `{ "z" : {"unknown": [9007199254740993, "\\u0061"]}, "backend" : "codex" }`
	if err := db.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Merge, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "demo"}, Attrs: map[string]string{"config": `{"harness":` + harness + `}`, "container_config": `{"MaxChildren":16,"Mounts":[{"Host":"/srv/x","Container":"x","RO":true}]}`}}); err != nil {
		t.Fatal(err)
	}
	_, _, containerCfg, err := groups.GroupConfig(db.Store, "demo")
	if err != nil || len(containerCfg) != 1 || containerCfg[0].Host != "/srv/x" {
		t.Fatalf("container config = %v, %v", containerCfg, err)
	}
	runDB := runedtest.Open(t)
	var got string
	var env map[string]string
	runtime := runedtest.FakeRuntime{Fn: func(_ context.Context, turn runed.Turn) runed.RunResult {
		got, env = turn.Env["ARIZUKO_HARNESS"], turn.Env
		return runed.RunResult{Outcome: runedv1.OutcomeOK}
	}}
	manager := runed.NewManager(runDB, runtime, runed.ManagerConfig{Cfg: cfg, Folders: &groupfolder.Resolver{GroupsDir: cfg.GroupsDir, IpcDir: cfg.IpcDir}})
	handler := runed.NewServer(manager, nil).Handler()
	var sentConfig []core.Mount
	var sentAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		var request runedv1.RunRequest
		if err := json.Unmarshal(body, &request); err != nil {
			t.Error(err)
		}
		sentConfig = request.Mounts
		sentAgent = request.Agent
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	loop := NewLoop(db, runedv1.NewClient(server.URL, "", 0), LoopConfig{})
	loop.StopQueue()
	check := func() {
		t.Helper()
		got = ""
		out, err := loop.dispatchRun(ctx, "demo", "topic", "web:demo", "turn", "timed-isolated:test", "hello", false, false, "")
		if err != nil || out.Outcome != runedv1.OutcomeOK {
			t.Fatalf("dispatch: %+v %v", out, err)
		}
		var want bytes.Buffer
		if err := json.Compact(&want, []byte(harness)); err != nil {
			t.Fatal(err)
		}
		if got != want.String() {
			t.Fatalf("harness = %q, want %q", got, want.String())
		}
	}
	if err := groups.SetGroupSettings(db.Store, "demo", map[string]json.RawMessage{"agent": json.RawMessage(`"fake"`)}); err != nil {
		t.Fatal(err)
	}
	check()
	if sentAgent != "fake" {
		t.Fatalf("agent = %q", sentAgent)
	}
	if len(sentConfig) != 1 || sentConfig[0].Host != "/srv/x" {
		t.Fatalf("dispatched container config = %v", sentConfig)
	}
	if err := groups.SetGroupOpen(db.Store, "demo", false); err != nil {
		t.Fatal(err)
	}
	check()
	if err := groups.SetGroupObserveWindow(db.Store, "demo", 10, 20); err != nil {
		t.Fatal(err)
	}
	check()
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	check()
	be := resreg.On(db.Obj())
	_, rows := routdManifest(t, be)
	sum, err := resreg.Checksum(be, resreg.SubsystemRoutd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resreg.Apply(ctx, be, resreg.SubsystemRoutd, sum, false, rows, nil); err != nil {
		t.Fatal(err)
	}
	check()
	// A group without a document runs on the instance defaults: its parent
	// document and top-level model or effort settings select nothing.
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo/child"}); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Merge, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "demo/child"}, Attrs: map[string]string{"config": `{"model":"flat-model","effort":"flat-effort"}`}}); err != nil {
		t.Fatal(err)
	}
	if out, err := loop.dispatchRun(ctx, "demo/child", "topic", "web:child", "turn-child", "timed-isolated:test", "hello", false, false, ""); err != nil || out.Outcome != runedv1.OutcomeOK {
		t.Fatalf("child dispatch: %+v %v", out, err)
	}
	if _, ok := env["ARIZUKO_HARNESS"]; ok || strings.Contains(fmt.Sprint(env), "flat-") {
		t.Fatalf("child env = %v, want no harness and no flat setting", env)
	}
	if err := db.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Merge, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "demo"}, Attrs: map[string]string{"config": `{`}}); err != nil {
		t.Fatal(err)
	}
	if _, err := loop.dispatchRun(ctx, "demo", "topic", "web:demo", "turn", "timed-isolated:test", "hello", false, false, ""); err == nil {
		t.Fatal("malformed settings accepted")
	}
}
