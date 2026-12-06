package folders

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
)

// A subscription carries TWO folder coordinates, so the group delete purges by
// EITHER end: leaving the observer's row hands the next tenant of that path
// another folder's inbound messages, and leaving the source's row hands its
// messages to whoever takes the observer's path.
//
// Drop either entityScopePurge entry for GroupWatchers and one half of this
// goes red.
func TestAGroupDeleteTakesTheSubscriptionsAtBothEnds(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, f := range []string{"doomed", "keeper", "doomed/kid"} {
		if err := groups.PutGroupRow(s, core.Group{Folder: f, AddedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	subs := [][2]string{
		{"doomed", "keeper"},     // the deleted folder observes
		{"keeper", "doomed"},     // the deleted folder is observed
		{"doomed/kid", "keeper"}, // a child of the deleted folder observes
		{"keeper", "keeper"},     // neither end is inside the subtree
	}
	for _, pair := range subs {
		if err := groups.AddGroupWatcher(s, pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, err := DeleteGroup(s, "doomed"); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}

	if got := groups.WatchedSources(s, "doomed"); len(got) != 0 {
		t.Errorf("the deleted folder still watches %v; the next tenant of that path reads "+
			"another folder's messages as ambient context", got)
	}
	if got := groups.WatchedSources(s, "doomed/kid"); len(got) != 0 {
		t.Errorf("a child of the deleted folder still watches %v", got)
	}
	watched := groups.WatchedSources(s, "keeper")
	if len(watched) != 1 || watched[0] != "keeper" {
		t.Errorf("keeper watches %v, want [keeper]: the subscription naming the deleted "+
			"folder as its SOURCE survived, so its messages reach whoever takes that path — "+
			"or the surviving pair went with it", watched)
	}
	if n := storetest.CountItems(t, s, schema.GroupWatchers, schema.OwnerRoutd); n != 1 {
		t.Fatalf("%d subscriptions left, want the one naming neither end", n)
	}
}

// TestDeleteGroup_CascadesEveryPointerAtomically pins the ONE delete. The
// operator's `arizuko group rm` used to call a bare `DELETE FROM groups`
// (DeleteGroupRow) while routd's rollback called a cascading twin, so the only
// delete an operator could actually run left routes aimed at a dead folder and
// scheduled_tasks timed fired forever (BUGS L66/L67). marinade still carries 1
// orphan route and 4 orphan engagement rows from that path.
func TestDeleteGroup_CascadesEveryPointerAtomically(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := groups.PutGroupRow(s, core.Group{Folder: "doomed", AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := groups.PutGroupRow(s, core.Group{Folder: "keeper", AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(s, core.Route{Seq: 0, Match: "room=x", Target: "doomed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(s, core.Route{Seq: 1, Match: "room=y", Target: "doomed?observe"}); err != nil {
		t.Fatal(err)
	}
	if _, err := routes.PutRouteRow(s, core.Route{Seq: 2, Match: "room=z", Target: "keeper"}); err != nil {
		t.Fatal(err)
	}
	if err := tasks.SeedDefaultTasks(s, "doomed", "doomed"); err != nil {
		t.Fatal(err)
	}
	if err := tasks.SeedDefaultTasks(s, "keeper", "keeper"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := DeleteGroup(s, "doomed"); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}

	if _, ok := groups.GroupByFolder(s, "doomed"); ok {
		t.Error("the groups row survived its own delete")
	}
	for _, c := range []struct {
		what string
		got  int
		want int
	}{
		{"routes aimed at doomed", routesTo(t, s, "doomed"), 0},
		{"doomed's tasks", tasksOwnedBy(t, s, "doomed"), 0},
	} {
		if c.got != c.want {
			t.Errorf("%s left %d row(s), want %d", c.what, c.got, c.want)
		}
	}
	// A sibling folder must not be touched: the purge keys on the exact
	// folder, and `doomed` is a prefix of nothing here by accident.
	if _, ok := groups.GroupByFolder(s, "keeper"); !ok {
		t.Error("keeper's group row went with doomed's")
	}
	if kept := routesTo(t, s, "keeper"); kept != 1 {
		t.Errorf("keeper's route count = %d, want 1", kept)
	}
	if keptTasks := tasksOwnedBy(t, s, "keeper"); keptTasks == 0 {
		t.Error("keeper lost its tasks: the purge is not scoped to the deleted folder")
	}
}

func TestResolveAllowlistAncestry(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatalf("OpenMem: %v", err)
	}
	defer s.Close()
	// The instance-wide floor a routd.db is born with (folders.SeedRoutdFloor,
	// which routd's opener calls): anthropic.com, api.anthropic.com.
	if err := SeedRoutdFloor(context.Background(), s.Obj()); err != nil {
		t.Fatalf("SeedRoutdFloor: %v", err)
	}

	if err := groups.AddNetworkRule(s, "acme", "github.com", "test"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := groups.AddNetworkRule(s, "acme/eng", "npmjs.org", "test"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := groups.AddNetworkRule(s, "acme/eng/sre", "pagerduty.com", "test"); err != nil {
		t.Fatalf("Add: %v", err)
	}

	tests := []struct {
		folder string
		want   []string
	}{
		{
			folder: "",
			want:   []string{"anthropic.com", "api.anthropic.com"},
		},
		{
			folder: "acme",
			want:   []string{"anthropic.com", "api.anthropic.com", "github.com"},
		},
		{
			folder: "acme/eng",
			want:   []string{"anthropic.com", "api.anthropic.com", "github.com", "npmjs.org"},
		},
		{
			folder: "acme/eng/sre",
			want:   []string{"anthropic.com", "api.anthropic.com", "github.com", "npmjs.org", "pagerduty.com"},
		},
	}

	for _, tc := range tests {
		got, err := groups.ResolveAllowlist(s, tc.folder)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", tc.folder, err)
		}
		sort.Strings(got)
		sort.Strings(tc.want)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Resolve(%q):\n got  %v\n want %v", tc.folder, got, tc.want)
		}
	}
}

func TestDeferredTurnRetirementFencesLateWrites(t *testing.T) {
	ctx := t.Context()
	s := openTurnEntities(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	msg, err := messages.AppendMessage(s, core.Message{ID: "input", ChatJID: "web:retire", Timestamp: now})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := turns.OpenTurnContext(s, "retire", "demo", "", msg.ChatJID, "u", "", nil); err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	tc, _ := turns.TurnContextOf(s, "retire")
	tc.InputLast, tc.NextAttemptAt = messages.MessageCursor(msg), now.Add(time.Hour)
	if ok, err := turns.DeferTurn(ctx, s, turns.DeferredTurn{Turn: tc}); err != nil || !ok {
		t.Fatalf("defer: %v %v", ok, err)
	}
	saved, _ := turns.TurnContextOf(s, tc.TurnID)
	if _, _, err := DeleteGroup(s, "demo"); err != nil {
		t.Fatal(err)
	}
	if ok, err := turns.ClaimDeferredTurn(ctx, s, saved, "new", tc.NextAttemptAt); err != nil || ok {
		t.Fatalf("claim after deletion: %v %v", ok, err)
	}
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := turns.ClaimDeferredTurn(ctx, s, saved, "new", tc.NextAttemptAt); err != nil || ok {
		t.Fatalf("claim after recreation: %v %v", ok, err)
	}
	late := tc
	late.RetryCount = saved.RetryCount
	if ok, err := turns.DeferTurn(ctx, s, turns.DeferredTurn{Turn: late, PriorCursor: tc.InputLast}); err != nil || ok {
		t.Fatalf("late defer: %v %v", ok, err)
	}
	retired, _ := turns.TurnContextOf(s, tc.TurnID)
	if retired.State != schema.TurnDone {
		t.Fatalf("retired turn: %+v", retired)
	}
}

// routesTo counts the rules aimed at one folder, its topics included.
func routesTo(t *testing.T, s *store.Store, folder string) int {
	t.Helper()
	rows, err := routes.RouteTable(s)
	if err != nil {
		t.Fatalf("RouteTable: %v", err)
	}
	n := 0
	for _, r := range rows {
		if r.Target == folder || strings.HasPrefix(r.Target, folder+"#") {
			n++
		}
	}
	return n
}

// tasksOwnedBy counts one folder's scheduled tasks, read as root so the count
// is the whole table's and not a scope's.
func tasksOwnedBy(t *testing.T, s *store.Store, folder string) int {
	t.Helper()
	n := 0
	for _, task := range tasks.ListTasks(s, "", true) {
		if task.Owner == folder {
			n++
		}
	}
	return n
}
