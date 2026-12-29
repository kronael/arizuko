package folders

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"

	"github.com/kronael/arizuko/audit"
)

// What a group delete takes away, and what it leaves.
//
// AN ENTITY HAS NO FOREIGN KEY, so nothing here rides on a cascade: every row a
// delete removes is removed by store/folders/folder_purge.go's purge, explicitly, by
// the same containment predicate for every scope. web_routes and route_tokens
// are two of the scopes it names (BUGS L253).

// seedWebRoute writes one web_route item. routd owns every write of this
// entity (web_routes.go says so), so the fixture addresses the coordinate and
// the attribute names that file EXPORTS rather than minting a second spelling.
func seedWebRoute(t *testing.T, s *store.Store, prefix, folder string) {
	t.Helper()
	key, err := ingress.WebRouteKey(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Put, Entity: schema.WebRoutes, Key: key,
		Attrs: map[string]string{
			ingress.AttrWebAccess:    "public",
			schema.AttrWebFolder:     folder,
			ingress.AttrWebCreatedAt: core.NowTS(),
		},
	}); err != nil {
		t.Fatalf("seed web route %s: %v", prefix, err)
	}
}

func countWebRoutes(t *testing.T, s *store.Store, folder string) int {
	t.Helper()
	all, err := ingress.AllWebRoutes(s)
	if err != nil {
		t.Fatalf("AllWebRoutes: %v", err)
	}
	n := 0
	for _, wr := range all {
		if wr.Folder == folder {
			n++
		}
	}
	return n
}

// TestWebRoutes_PurgedOnGroupDelete: deleting a group removes its web_routes.
func TestWebRoutes_PurgedOnGroupDelete(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}
	seedWebRoute(t, s, "/pub/acme/", "acme")
	if got := countWebRoutes(t, s, "acme"); got != 1 {
		t.Fatalf("seed: want 1 web_route, got %d", got)
	}

	if _, _, err := DeleteGroup(s, "acme"); err != nil {
		t.Fatal(err)
	}
	if got := countWebRoutes(t, s, "acme"); got != 0 {
		t.Fatalf("after group delete: want 0 web_routes, got %d", got)
	}
}

// TestRouteTokens_PurgedOnGroupDelete: deleting a group removes the delivery
// bearers it owns, so a revoked folder's token stops resolving.
func TestRouteTokens_PurgedOnGroupDelete(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}
	raw := routes.GenRouteToken()
	if err := routes.InsertRouteToken(s, raw, routes.RouteToken{
		JID:         "web:acme",
		OwnerFolder: "acme",
	}); err != nil {
		t.Fatal(err)
	}
	if got := routes.ListRouteTokens(s, "acme"); len(got) != 1 {
		t.Fatalf("seed: want 1 route_token, got %d", len(got))
	}

	if _, _, err := DeleteGroup(s, "acme"); err != nil {
		t.Fatal(err)
	}
	if got := routes.ListRouteTokens(s, "acme"); len(got) != 0 {
		t.Fatalf("after group delete: want 0 route_tokens, got %d", len(got))
	}
	if _, ok := routes.LookupRouteToken(s, raw); ok {
		t.Fatal("after group delete: token still resolves (the purge did not fire)")
	}
}

// TestFK_HistoryTablesStrandOnGroupDelete verifies that history tables
// (messages, audit_log) are NOT deleted on group removal — per store/README.md they
// must strand. This pins the absence of a FK on these tables.
func TestFK_HistoryTablesStrandOnGroupDelete(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}
	if err := messages.PutMessage(s, core.Message{
		ID: "m1", ChatJID: "acme", Sender: "u", Content: "hi", Timestamp: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.EmitTo(t.Context(), s.Obj(), audit.Event{
		Category: "mutation", Action: "group.test", Actor: "system",
		Folder: "acme", Outcome: "ok",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DeleteGroup(s, "acme"); err != nil {
		t.Fatal(err)
	}
	// History strands by spec.
	msgs, err := messages.MessagesSince(s, "acme", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	n := len(msgs)
	if n != 1 {
		t.Fatalf("messages stranded count: want 1, got %d", n)
	}
	stranded := 0
	for _, r := range storetest.AuditRowsFor(t, s, "group.test") {
		if r.Folder == "acme" {
			stranded++
		}
	}
	if stranded != 1 {
		t.Fatalf("stranded audit rows: want 1, got %d", stranded)
	}
}

// TestHotTier_PurgedOnGroupDelete pins the four verdicts the hot tier's move
// changed, and the one it did not.
//
// Three of them are a straight purge: a session resumes the last tenant's agent
// transcript, a reply state hands it a live engagement window, and a queued
// system event arrives in its first prompt. `system_messages` is the one whose
// verdict CHANGED — its blocker was "the column is `folder` in routd.db and
// `group_id` in messages.db", and an item has no column (BUGS L253's shape).
//
// `chats` is the fourth and it is the one that is CLEARED rather than deleted:
// the chat outlives the folder because it carries its own dispatch cursor, so
// what goes is the binding and not the item. A purge that deleted it would throw
// the cursor away and the next inbound would re-feed the chat's whole history.
func TestHotTier_PurgedOnGroupDelete(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	if err := groups.PutGroupRow(s, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}
	// A sibling sharing the leading characters: a green result must mean the
	// subtree went, not the table.
	if err := groups.PutGroupRow(s, core.Group{Folder: "acmeworks"}); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetSession(s, "acme/inbox", "#deploy", "sess-1"); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetSession(s, "acmeworks", "", "sess-2"); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetLastReply(s, "web:acme", "", "m-1", "acme"); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetLastReply(s, "web:other", "", "m-2", "acmeworks"); err != nil {
		t.Fatal(err)
	}
	if err := chats.EnqueueSystemMessage(s, "acme/inbox", "system", "note", "queued"); err != nil {
		t.Fatal(err)
	}
	if err := chats.EnqueueSystemMessage(s, "acmeworks", "system", "note", "kept"); err != nil {
		t.Fatal(err)
	}
	const jid = "slack:T/C/A"
	if err := chats.SetStickyGroup(s, jid, "acme/inbox"); err != nil {
		t.Fatal(err)
	}
	if err := chats.SetStickyTopic(s, jid, "#deploy"); err != nil {
		t.Fatal(err)
	}
	cursor := core.NowTS()
	if err := chats.SetAgentCursor(s, jid, schema.MsgStamp(cursor, "m1")); err != nil {
		t.Fatal(err)
	}

	if _, _, err := DeleteGroup(s, "acme"); err != nil {
		t.Fatal(err)
	}

	if id, ok := chats.GetSession(s, "acme/inbox", "#deploy"); ok {
		t.Errorf("the deleted subtree's session survived (%q): the next tenant resumes the "+
			"last one's transcript", id)
	}
	if got := chats.LastReplyID(s, "web:acme", ""); got != "" {
		t.Errorf("the deleted folder's reply state survived: %q", got)
	}
	queued, err := chats.QueuedSystemMessages(ctx, s, "acme/inbox")
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 0 {
		t.Errorf("%d queued system events survived the delete; they arrive in the next "+
			"tenant's first prompt", len(queued))
	}

	group, topic, err := chats.StickyPins(s, jid)
	if err != nil {
		t.Fatal(err)
	}
	if group != "" || topic != "" {
		t.Errorf("the chat still points at the deleted folder: (%q, %q)", group, topic)
	}
	want := schema.MsgStamp(cursor, "m1")
	if got, _ := chats.AgentCursor(s, jid); got != want {
		t.Errorf("the chat's dispatch cursor = %q, want %q — the purge deleted the item "+
			"instead of clearing the binding, and the chat re-feeds its whole history",
			got, want)
	}

	// The sibling is untouched, or the purge widened onto the whole table.
	if _, ok := chats.GetSession(s, "acmeworks", ""); !ok {
		t.Error("the purge widened onto the sibling folder's session")
	}
	if got := chats.LastReplyID(s, "web:other", ""); got != "m-2" {
		t.Errorf("the purge widened onto the sibling folder's reply state: %q", got)
	}
	kept, err := chats.QueuedSystemMessages(ctx, s, "acmeworks")
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 {
		t.Errorf("the purge widened onto the sibling folder's queue: %d events left", len(kept))
	}
}

// Deleting a folder empties the feed partition of every folder UNDER it, not
// only the named one. The subtree is read off `groups`, and the purge deletes
// those very rows, so a read taken after it names nothing and each child's
// partition survives for the next tenant of that path to inherit.
func TestMessageFolders_ChildPartitionPurgedOnGroupDelete(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, f := range []string{"acme", "acme/support"} {
		if err := groups.PutGroupRow(s, core.Group{Folder: f}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	for _, f := range []string{"acme", "acme/support"} {
		if err := s.WriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: schema.MessageFolders,
			Key:   objstore.Key{Partition: f, Sort: "2026-09-12T00:00:00.000000000Z\x1fm1"},
			Attrs: map[string]string{"chat_jid": "telegram:1"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := DeleteGroup(s, "acme"); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	for _, f := range []string{"acme", "acme/support"} {
		items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.MessageFolders, Partition: f})
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 0 {
			t.Errorf("%s kept %d feed items after its tree was deleted", f, len(items))
		}
	}
}

// A folder's grants go with it, wherever they reach: a later folder of the same
// name starts with none of them.
func TestFolderGrants_PurgedOnGroupDelete(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "acme"}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []core.ACLRow{
		{Principal: "folder:acme", Action: "mcp:list_packages", Scope: "**", Effect: "allow"},
		{Principal: "folder:acme", Action: "mcp:send", Scope: "other", Effect: "allow"},
		{Principal: "folder:other", Action: "mcp:send", Scope: "other", Effect: "allow"},
	} {
		if err := acl.PutACLRow(s, row); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := DeleteGroup(s, "acme"); err != nil {
		t.Fatal(err)
	}
	if rows, err := acl.ListACL(s, "folder:acme"); err != nil || len(rows) != 0 {
		t.Errorf("the deleted folder keeps %+v, %v", rows, err)
	}
	if rows, err := acl.ListACL(s, "folder:other"); err != nil || len(rows) != 1 {
		t.Errorf("another folder's grants = %+v, %v; want its one row", rows, err)
	}
}
