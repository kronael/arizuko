package groups

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

type concurrentGroupEdit struct {
	objstore.Store
	base  *store.Store
	fired bool
}

func (s *concurrentGroupEdit) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	items, err := s.Store.Query(ctx, q)
	if err == nil && q.Entity == schema.Groups && !s.fired {
		s.fired = true
		if err := SetGroupOpen(s.base, "world", false); err != nil {
			return nil, err
		}
	}
	return items, err
}

func TestPartialGroupSettingsRefuseConcurrentEdit(t *testing.T) {
	for name, edit := range map[string]func(*store.Store) error{
		"open":   func(s *store.Store) error { return SetGroupOpen(s, "world", true) },
		"window": func(s *store.Store) error { return SetGroupObserveWindow(s, "world", 2, 100) },
		"settings": func(s *store.Store) error {
			return SetGroupSettings(s, "world", map[string]json.RawMessage{"x": json.RawMessage(`1`)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := storetest.OpenMem(t)
			putBareGroup(t, base, "world")
			fault := &concurrentGroupEdit{Store: base.Obj(), base: base}
			if err := edit(store.NewOver(fault)); err == nil || !fault.fired {
				t.Fatalf("edit error = %v, concurrent edit = %v", err, fault.fired)
			}
			group, ok := GroupByFolder(base, "world")
			if !ok || group.Open {
				t.Fatalf("concurrent visibility change lost: %+v", group)
			}
		})
	}
}

// putBareGroup is a test helper: minimal PutGroup that lands a row with
// the schema defaults applied (open=1, observe-window NULLs).
func putBareGroup(t *testing.T, s *store.Store, folder string) {
	t.Helper()
	if err := PutGroupRow(s, core.Group{Folder: folder, AddedAt: time.Now()}); err != nil {
		t.Fatalf("PutGroup(%q): %v", folder, err)
	}
}

func TestSetGroupOpen_Flip(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "main/a")
	group, ok := GroupByFolder(s, "main/a")
	if !ok || !group.Open {
		t.Fatal("fresh row should be open")
	}
	if err := SetGroupOpen(s, "main/a", false); err != nil {
		t.Fatal(err)
	}
	group, ok = GroupByFolder(s, "main/a")
	if !ok || group.Open {
		t.Fatal("after SetGroupOpen(false) should be closed")
	}
	if err := SetGroupOpen(s, "main/a", true); err != nil {
		t.Fatal(err)
	}
	group, ok = GroupByFolder(s, "main/a")
	if !ok || !group.Open {
		t.Fatal("after SetGroupOpen(true) should be open")
	}
}

func TestGroupObserveWindow_NULLBehavior(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "main/a")
	m, c, err := GroupObserveWindow(s, "main/a")
	if err != nil || m != -1 || c != -1 {
		t.Fatalf("NULL caps = (%d,%d), %v; want (-1,-1)", m, c, err)
	}
	if err := SetGroupObserveWindow(s, "main/a", 25, 8000); err != nil {
		t.Fatal(err)
	}
	m, c, err = GroupObserveWindow(s, "main/a")
	if err != nil || m != 25 || c != 8000 {
		t.Fatalf("after set = (%d,%d), %v; want (25,8000)", m, c, err)
	}
}

func TestSetGroupObserveWindow_ClearViaNegOne(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "main/a")
	if err := SetGroupObserveWindow(s, "main/a", 25, 8000); err != nil {
		t.Fatal(err)
	}
	// Clear messages, keep chars set.
	if err := SetGroupObserveWindow(s, "main/a", -1, 8000); err != nil {
		t.Fatal(err)
	}
	m, c, err := GroupObserveWindow(s, "main/a")
	if err != nil || m != -1 || c != 8000 {
		t.Fatalf("partial clear = (%d,%d), %v; want (-1,8000)", m, c, err)
	}
	// Clear both.
	if err := SetGroupObserveWindow(s, "main/a", -1, -1); err != nil {
		t.Fatal(err)
	}
	m, c, err = GroupObserveWindow(s, "main/a")
	if err != nil || m != -1 || c != -1 {
		t.Fatalf("full clear = (%d,%d), %v; want (-1,-1)", m, c, err)
	}
}

// A leftover MaxChildren key in container_config (written before the prototype
// spawn was removed) must decode harmlessly: core.GroupConfig no longer has the
// field, and the unknown key must neither error nor disturb Mounts. This
// is why the removal shipped without a data migration.
func TestGroupByFolder_IgnoresLeftoverMaxChildren(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "rhias")
	// core.GroupConfig cannot render the leftover key, so the fixture writes the
	// attribute groups.go declares for the spawn document.
	key, err := GroupKey("rhias")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Groups, Key: key,
		Attrs: map[string]string{
			attrGrpContainerConfig: `{"Mounts":null,"Timeout":90000000000,"MaxChildren":16}`,
		},
	}); err != nil {
		t.Fatal(err)
	}

	g, ok := GroupByFolder(s, "rhias")
	if !ok {
		t.Fatal("group not found")
	}
	if g.Config.Mounts != nil {
		t.Errorf("Mounts = %v, want nil — leftover keys must not disturb decoding", g.Config.Mounts)
	}
}

// The group row carries `open` and the observe windows so ONE read answers the
// settings page, instead of a dashboard reaching into this DB for them
// (dashd/README.md). Their defaults must match the accessors they replace, or a group with
// no config key reads as closed and capped at nothing.
func TestGroupRowProjectsConfigDefaultsLikeTheAccessors(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	if err := PutGroupRow(s, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}

	g, ok := GroupByFolder(s, "acme")
	if !ok {
		t.Fatal("group not found")
	}
	// A group with no `open` key is OPEN.
	if !g.Open {
		t.Errorf("Open = %v; a group with no key is open", g.Open)
	}
	// An unset window is -1 (no cap), never 0 (a cap of nothing).
	wantM, wantC, err := GroupObserveWindow(s, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if g.ObserveWindowMessages != wantM || g.ObserveWindowChars != wantC {
		t.Errorf("row window = (%d,%d), accessor = (%d,%d)",
			g.ObserveWindowMessages, g.ObserveWindowChars, wantM, wantC)
	}
	if g.ObserveWindowMessages != -1 {
		t.Errorf("unset window = %d, want -1", g.ObserveWindowMessages)
	}
}

// Set values reach the row, and the accessors and the row keep agreeing.
func TestGroupRowTracksTheSetters(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	if err := PutGroupRow(s, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}
	if err := SetGroupOpen(s, "acme", false); err != nil {
		t.Fatal(err)
	}
	if err := SetGroupObserveWindow(s, "acme", 12, 3400); err != nil {
		t.Fatal(err)
	}

	g, _ := GroupByFolder(s, "acme")
	if g.Open {
		t.Error("row still reports open after SetGroupOpen(false)")
	}
	if g.ObserveWindowMessages != 12 || g.ObserveWindowChars != 3400 {
		t.Errorf("row window = (%d,%d), want (12,3400)", g.ObserveWindowMessages, g.ObserveWindowChars)
	}

	// PutGroup writes container_config, never config — so a round-trip through
	// core.Group must not clobber what the setters wrote.
	if err := PutGroupRow(s, g); err != nil {
		t.Fatal(err)
	}
	again, _ := GroupByFolder(s, "acme")
	if again.Open || again.ObserveWindowMessages != 12 {
		t.Errorf("a PutGroup round-trip clobbered config values: %+v", again)
	}
}

// A group's config can set the turn effort beside the model; a value outside
// the harness's levels counts as unset, so the instance default applies.
func TestGroupHarnessWrite(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "team")
	if err := SetGroupOpen(s, "team", false); err != nil {
		t.Fatal(err)
	}
	value := `{"backend":"codex","extra":9007199254740993}`
	if err := SetGroupSettings(s.AsUser("alice"), "team", map[string]json.RawMessage{"harness": []byte(value)}); err != nil {
		t.Fatal(err)
	}
	g, ok := GroupByFolder(s, "team")
	if !ok || string(g.Harness) != value || g.Open {
		t.Fatalf("group = %+v", g)
	}
	for _, invalid := range []string{`null`, `[]`, `1`, `{"bad"`} {
		if SetGroupSettings(s, "team", map[string]json.RawMessage{"harness": []byte(invalid)}) == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
	if err := SetGroupSettings(s, "team", map[string]json.RawMessage{"harness": nil}); err != nil {
		t.Fatal(err)
	}
	g, _ = GroupByFolder(s, "team")
	if len(g.Harness) != 0 || g.Open {
		t.Fatalf("cleared group = %+v", g)
	}
}

type harnessBatchProbe struct {
	objstore.Store
	writes []objstore.Write
}

func (p *harnessBatchProbe) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	p.writes = writes
	return p.Store.GuardedBatch(ctx, checks, writes)
}

func TestGroupHarnessAuditBatch(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "team")
	probe := &harnessBatchProbe{Store: s.Obj()}
	if err := SetGroupSettings(store.NewOver(probe).AsUser("alice"), "team", map[string]json.RawMessage{"harness": []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if len(probe.writes) < 2 || probe.writes[0].Entity != schema.Groups || probe.writes[1].Entity != audit.Entity {
		t.Fatalf("writes = %+v", probe.writes)
	}
}

func TestGroupAgent(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "demo")
	if got, err := groupAgentForTest(s, "demo"); err != nil || got != "" {
		t.Fatalf("default: %q %v", got, err)
	}
	if err := SetGroupOpen(s, "demo", false); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		value string
		valid bool
	}{{`"ant"`, true}, {`"fake"`, true}, {`0`, false}, {`1`, false}, {`"../bad"`, false}, {`null`, false}, {`true`, false}, {`2`, false}} {
		err := SetGroupSettings(s, "demo", map[string]json.RawMessage{"agent": json.RawMessage(test.value)})
		if (err == nil) != test.valid || (err != nil && err.Error() != "invalid group agent: "+test.value) {
			t.Errorf("set %s: %v", test.value, err)
		}
	}
	if got, err := groupAgentForTest(s, "demo"); err != nil || got != "fake" {
		t.Fatalf("agent: %q %v", got, err)
	}
	if g, ok, err := GroupByFolderChecked(s, "demo"); err != nil || !ok || g.Open {
		t.Fatalf("agent write changed open: %+v, ok=%v, err=%v", g, ok, err)
	}
	for _, raw := range []string{`{"agent":0}`, `{"agent":"../bad"}`, `{"agent":null}`} {
		if err := s.WriteEntities(context.Background(), nil, objstore.Write{Op: objstore.Merge, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: "demo"}, Attrs: map[string]string{"config": raw}}); err != nil {
			t.Fatal(err)
		}
		if _, err := groupAgentForTest(s, "demo"); err == nil {
			t.Errorf("read accepted %s", raw)
		}
	}
}

func groupAgentForTest(s *store.Store, folder string) (string, error) {
	g, _, err := GroupByFolderChecked(s, folder)
	return g.Agent, err
}

func putRawConfig(t *testing.T, s *store.Store, folder, raw string) {
	t.Helper()
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{Op: objstore.Merge, Entity: schema.Groups, Key: objstore.Key{Partition: schema.OwnerRoutd, Sort: folder}, Attrs: map[string]string{"config": raw}}); err != nil {
		t.Fatal(err)
	}
}

func storedConfig(t *testing.T, s *store.Store, folder string) string {
	t.Helper()
	it, ok, err := groupItem(context.Background(), s, folder)
	if err != nil || !ok {
		t.Fatalf("group %q: ok=%v err=%v", folder, ok, err)
	}
	return it.Attrs[attrGrpConfig]
}

// A stored settings document that does not parse is a read failure for every
// reader and setter, and a refused set leaves the stored bytes as they were.
func TestMalformedSettingsFailVisibly(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "main/a")
	putBareGroup(t, s, "main/b")
	malformed := `{"open":0,"future":{"x":1},"bad"`
	putRawConfig(t, s, "main/b", malformed)

	if m, c, err := GroupObserveWindow(s, "main/b"); err == nil || !strings.Contains(err.Error(), "invalid settings JSON") {
		t.Errorf("GroupObserveWindow over a malformed row = (%d,%d), err = %v", m, c, err)
	}
	for name, set := range map[string]func() error{
		"SetGroupOpen":          func() error { return SetGroupOpen(s, "main/b", true) },
		"SetGroupObserveWindow": func() error { return SetGroupObserveWindow(s, "main/b", 5, 6) },
	} {
		if err := set(); err == nil || !strings.Contains(err.Error(), "invalid settings JSON") {
			t.Errorf("%s over a malformed document: err = %v", name, err)
		}
		if got := storedConfig(t, s, "main/b"); got != malformed {
			t.Errorf("%s rewrote the stored document to %s", name, got)
		}
	}
}

// An absent settings document is the empty document, not a failure.
func TestAbsentSettingsReadAsEmpty(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putBareGroup(t, s, "main/a")
	putBareGroup(t, s, "main/b")
	if m, c, err := GroupObserveWindow(s, "main/b"); err != nil || m != -1 || c != -1 {
		t.Fatalf("observe window = (%d,%d), %v", m, c, err)
	}
	if err := SetGroupOpen(s, "main/b", false); err != nil {
		t.Fatal(err)
	}
	if err := SetGroupObserveWindow(s, "main/b", 5, 6); err != nil {
		t.Fatal(err)
	}
}

// AllGroups is a visibility listing, and it must answer nil rather than a
// truncated list when the store cannot be read.
func TestAllGroups_FailsClosedOnStoreError(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	if err := PutGroupRow(s, core.Group{Folder: "atlas"}); err != nil {
		t.Fatal(err)
	}
	if got := AllGroups(s); len(got) != 1 {
		t.Fatalf("precondition: AllGroups = %d, want 1", len(got))
	}
	storetest.DropEntity(t, raw, schema.Groups)
	if got := AllGroups(s); got != nil {
		t.Errorf("AllGroups on an unreadable store = %+v, want nil (fail closed)", got)
	}
}

// TestAnUpsertLeavesTheInstantTheFolderAppeared is putGroup's Init half.
//
// `added_at` is when the folder appeared, and every caller but the CLI passes
// time.Now(), so an upsert that merged it would overwrite that fact with the
// instant of the newest write — and the operator's group page, which reads it,
// would report every folder as created just now.
func TestAnUpsertLeavesTheInstantTheFolderAppeared(t *testing.T) {
	s := storetest.OpenMem(t)
	born := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := PutGroupRow(s, core.Group{Folder: "atlas/eng", AddedAt: born}); err != nil {
		t.Fatalf("create the group: %v", err)
	}
	if err := PutGroupRow(s, core.Group{
		Folder: "atlas/eng", AddedAt: time.Now(), Product: "chat",
	}); err != nil {
		t.Fatalf("upsert the group: %v", err)
	}
	g, ok := GroupByFolder(s, "atlas/eng")
	if !ok {
		t.Fatal("the group is gone after its own upsert")
	}
	if !g.AddedAt.Equal(born) {
		t.Errorf("added_at is %v, want %v: it is what the item is BORN with, so an upsert "+
			"states it on the create and never again", g.AddedAt, born)
	}
	if g.Product != "chat" {
		t.Errorf("product is %q, want chat: the merged half did not land", g.Product)
	}
}

func TestAnUpsertKeepsTheSettingsItDoesNotState(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := PutGroupRow(s, core.Group{Folder: "atlas", AddedAt: time.Now()}); err != nil {
		t.Fatalf("create the group: %v", err)
	}
	if err := SetGroupOpen(s, "atlas", false); err != nil {
		t.Fatalf("close the group: %v", err)
	}
	if err := PutGroupRow(s, core.Group{
		Folder: "atlas", AddedAt: time.Now(),
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	g, ok := GroupByFolder(s, "atlas")
	if !ok {
		t.Fatal("the group is gone")
	}
	if g.Open {
		t.Error("the upsert changed the open setting")
	}
}

func TestGroupCRUD(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	g := core.Group{
		Folder:  "main",
		AddedAt: time.Now(),
	}
	if err := PutGroupRow(s, g); err != nil {
		t.Fatal(err)
	}

	all := AllGroups(s)
	if len(all) != 1 {
		t.Fatalf("expected 1 group, got %d", len(all))
	}
	if _, ok := all["main"]; !ok {
		t.Fatal("group not found by folder key")
	}
}
