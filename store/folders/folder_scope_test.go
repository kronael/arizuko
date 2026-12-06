package folders

import (
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"github.com/kronael/arizuko/store/turns"
)

// TestFolderScope_ClassifiesEveryDeclaredEntity is what makes "the purge is
// complete" checkable rather than asserted. Every entity carries a verdict:
// purged, kept with a reason, or named as an unpurged folder coordinate. An
// entity joining an owner's declaration arrives here first, so the question of
// whether it confers on a folder cannot be skipped the way it was for acl
// (BUGS L198).
//
// The DECLARATION is the source, not a live store's table list: EntitiesByOwner
// is what every owner's boot makes, so an entity added there is covered the
// moment it is written, with no instance to walk and no boot to wait for.
func TestFolderScope_ClassifiesEveryDeclaredEntity(t *testing.T) {
	var missing []string
	seen := map[string]bool{}
	for _, owner := range []string{schema.OwnerRoutd, schema.OwnerOnbod} {
		for _, entity := range schema.EntitiesByOwner[owner] {
			if seen[entity] {
				continue
			}
			seen[entity] = true
			if !FolderScopeClassified(entity) {
				missing = append(missing, entity)
			}
		}
	}
	// audit's record and the version marker are declared by their own packages
	// and land in every owner, so they are asked for by name.
	for _, entity := range []string{"audit_log", schema.ScopeEntity} {
		if !FolderScopeClassified(entity) {
			missing = append(missing, entity)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("entities with no folder-scope verdict: %s\n"+
			"add each to EntityScopePurge, FolderScopeKeep or FolderScopeUnpurged in "+
			"store/schema/folder_scope.go, or to purgeFolderPartitions in store/folders/folder_purge.go",
			strings.Join(missing, ", "))
	}
}

// The twin question, and the half BUGS L302 records: a verdict for an entity no
// owner declares is a rule about a table that is not there, and it hides the
// entity it was renamed from. Another owner's entity is named ON PURPOSE, so it
// is enumerated here rather than derived.
func TestFolderScope_ClassifiesNothingUndeclared(t *testing.T) {
	// authd's and runed's, carried deliberately: the purge is one batch on
	// routd's tables and reaches no other owner, so "no" is the answer a reader
	// needs stated.
	declared := map[string]bool{
		"audit_log": true, schema.ScopeEntity: true,
		"auth_users": true, "session_log": true,
	}
	for _, owner := range []string{schema.OwnerRoutd, schema.OwnerOnbod} {
		for _, entity := range schema.EntitiesByOwner[owner] {
			declared[entity] = true
		}
	}
	var orphans []string
	for table := range schema.FolderScopeKeep {
		if !declared[table] {
			orphans = append(orphans, table)
		}
	}
	for table := range schema.FolderScopeUnpurged {
		if !declared[table] {
			orphans = append(orphans, table)
		}
	}
	for _, e := range schema.EntityScopePurge {
		if !declared[e.Entity] {
			orphans = append(orphans, e.Entity)
		}
	}
	for _, e := range schema.InviteScopePurge {
		if !declared[e.Entity] {
			orphans = append(orphans, e.Entity)
		}
	}
	for _, table := range folderPartitionPurge {
		if !declared[table] {
			orphans = append(orphans, table)
		}
	}
	sort.Strings(orphans)
	if len(orphans) > 0 {
		t.Fatalf("folder-scope verdicts for entities no owner declares: %s\n"+
			"delete each, or name it above with the owner it belongs to",
			strings.Join(orphans, ", "))
	}
}

// A delete whose groups row is already gone still sweeps the orphan rows under
// it, and now REPORTS them. Counting only the `groups` rows made that sweep
// indistinguishable from a no-op, so the CLI died "no group at X" and dashd
// answered 404 — both telling the operator to go and find rows that were
// already deleted (BUGS L323).
func TestDeleteGroupReportsTheOrphansItSweeps(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := acl.PutACLRow(s, core.ACLRow{
		Principal: "alice@x", Action: "admin", Scope: "ghost",
		Effect: acl.EffectAllow, GrantedBy: "test",
	}); err != nil {
		t.Fatalf("seed the orphan grant: %v", err)
	}
	if _, ok := groups.GroupByFolder(s, "ghost"); ok {
		t.Fatal("a groups row exists; this test checks nothing")
	}
	if pre, _ := acl.ListACL(s, "alice@x"); len(pre) == 0 {
		t.Fatal("the seed did not land; this test checks nothing")
	}

	removed, swept, err := DeleteGroup(s, "ghost")
	if err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}

	// The WORK happened.
	rows, err := acl.ListACL(s, "alice@x")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Scope == "ghost" {
			t.Errorf("the orphan grant survived the purge: %+v", r)
		}
	}
	// And the REPORT says so. `removed` stays 0 — there was no groups row — so
	// `swept` is the only thing that separates this from a folder that never
	// existed, which is exactly what the callers branch on.
	if removed != 0 {
		t.Errorf("removed = %d, want 0: there was no groups row to delete", removed)
	}
	if swept == 0 {
		t.Error("swept = 0, but the orphan grant is gone — a caller cannot tell " +
			"this sweep from a folder that never existed")
	}
}

// The counterpart, and the one that keeps the report honest: a folder with
// nothing under it reports nothing, so `swept > 0` still means work happened.
func TestDeleteGroupReportsNothingForAFolderThatNeverExisted(t *testing.T) {
	s := storetest.OpenMem(t)
	removed, swept, err := DeleteGroup(s, "no-such-folder")
	if err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	if removed != 0 || swept != 0 {
		t.Errorf("removed = %d, swept = %d, want 0 and 0", removed, swept)
	}
}

// An empty folder names the subtree of everything, so it is the one argument
// the sweep must refuse.
func TestDeleteGroupRefusesAnEmptyFolder(t *testing.T) {
	s := storetest.OpenMem(t)
	removed, _, err := DeleteGroup(s, "")
	if err != nil {
		t.Fatalf("an empty folder should be swallowed, not an error: %v", err)
	}
	if removed != 0 {
		t.Errorf("removed %d for an empty folder", removed)
	}
}

func TestDeleteGroupRetiresOnlyHeldSubtree(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, folder := range []string{"a", "a/child", "ab"} {
		if err := groups.PutGroupRow(s, core.Group{Folder: folder}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	cursor := messages.MessageCursor(core.Message{Timestamp: now, ID: "held"})
	later := messages.MessageCursor(core.Message{Timestamp: now.Add(time.Second), ID: "later"})
	for _, tc := range []struct{ id, folder, jid, state string }{
		{"held", "a/child", "web:held", schema.TurnRunning},
		{"ahead", "a", "web:ahead", schema.TurnRunning},
		{"other", "ab", "web:other", schema.TurnRunning},
		{"complete", "a/child", "web:complete", schema.TurnDone},
	} {
		if _, err := turns.OpenTurnContext(s, tc.id, tc.folder, "", tc.jid, "u", "", &turns.TurnAdmission{InputLast: cursor}); err != nil {
			t.Fatal(err)
		}
		if err := turns.SetTurnState(s, tc.id, tc.state); err != nil {
			t.Fatal(err)
		}
	}
	completed, _ := turns.TurnContextOf(s, "complete")
	other, _ := turns.TurnContextOf(s, "other")
	if err := chats.SetAgentCursor(s, "web:ahead", later); err != nil {
		t.Fatal(err)
	}
	_, swept, err := DeleteGroup(s, "a")
	if err != nil || swept != 4 {
		t.Fatalf("orphan retirement (two turns, two member edges): swept=%d err=%v", swept, err)
	}
	for _, id := range []string{"held", "ahead"} {
		tc, ok := turns.TurnContextOf(s, id)
		if !ok || tc.State != schema.TurnDone || !tc.RunReturned {
			t.Fatalf("turn %s not retired: %+v", id, tc)
		}
	}
	if got, err := chats.AgentCursor(s, "web:held"); err != nil || got != cursor {
		t.Fatalf("held cursor=%q err=%v", got, err)
	}
	if got, err := chats.AgentCursor(s, "web:ahead"); err != nil || got != later {
		t.Fatalf("cursor moved backwards: %q err=%v", got, err)
	}
	if got, _ := turns.TurnContextOf(s, "other"); !reflect.DeepEqual(got, other) {
		t.Fatalf("unrelated turn changed: %+v", got)
	}
	if got, _ := turns.TurnContextOf(s, "complete"); !reflect.DeepEqual(got, completed) {
		t.Fatalf("completed history changed: %+v", got)
	}
}

// FolderScopeClassified reports whether table carries a verdict in the
// folder-scope declaration; the completeness tests walk the schema through it.
func FolderScopeClassified(table string) bool {
	if _, ok := schema.FolderScopeKeep[table]; ok {
		return true
	}
	if _, ok := schema.FolderScopeUnpurged[table]; ok {
		return true
	}
	for _, scopes := range [][]schema.FolderScope{schema.EntityScopePurge, schema.InviteScopePurge} {
		for _, e := range scopes {
			if e.Entity == table {
				return true
			}
		}
	}
	return slices.Contains(folderPartitionPurge, table)
}
