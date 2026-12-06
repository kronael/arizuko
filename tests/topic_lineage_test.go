// Integration tests for session-spanning features shipped in ROUTING.md
// (topic lineage + plain-cp fork + cross-folder ambient + per-group
// observe-window) — MCP edge. Each test boots an in-memory store,
// wires RoutdFns the way routd does, binds an MCP socket, and drives
// the tool over the wire. Dashd HTTP coverage lives in
// dashd/admin_integration_test.go (different package).

package tests

import (
	"bytes"
	"context"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/tests/testutils"
)

// mcpHarness boots store + MCP socket + initialised client. folder
// drives auth tier via slash count (auth.Resolve).
type mcpHarness struct {
	S      *store.Store
	Client *mcpclient.Client
	Folder string
	Tmp    string

	ForkCalls []forkCall
}

type forkCall struct {
	Folder, Parent, Child string
	Force                 bool
}

func newMCPHarness(t *testing.T, folder string) *mcpHarness {
	t.Helper()
	tmp := t.TempDir()
	s := testutils.NewRoutdStore(t)

	h := &mcpHarness{S: s, Folder: folder, Tmp: tmp}

	// Per-group ambient writes need a real row.
	if err := groups.PutGroupRow(s, core.Group{Folder: folder, AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	gated := ipc.RoutdFns{
		ForkTopic: func(f, parent, child string, force bool) error {
			h.ForkCalls = append(h.ForkCalls, forkCall{f, parent, child, force})
			return chats.ForkTopic(s, f, parent, child, core.NewSessionID(), force)
		},
		SetGroupOpen: func(folder string, open bool) error { return groups.SetGroupOpen(s, folder, open) },
		SetGroupObserveWindow: func(folder string, msgs, chars int) error {
			return groups.SetGroupObserveWindow(s, folder, msgs, chars)
		},
		GroupObserveWindow: func(folder string) (int, int, error) { return groups.GroupObserveWindow(s, folder) },
	}
	db := ipc.StoreFns{
		PutMessage:          func(m core.Message) error { return messages.PutMessage(s, m) },
		DefaultFolderForJID: func(jid string) string { return routes.DefaultFolderForJID(s, jid) },
		// 5/33-paths-roles: authz is auth.Authorize on the ACTUAL target scope. The harness folder is
		// delegated admin over its OWN subtree (granted below), so it manages itself and
		// descendants but nothing outside — the containment is the grant scope, not tier.
		Authorize: func(scope, action string, params map[string]string) bool {
			return auth.Authorize(s, auth.Caller{Route: folder}, action, scope, params)
		},
	}
	// Grant the folder admin (covers every mcp: tool) over its own subtree.
	if err := acl.AddACLRow(s, core.ACLRow{
		Principal: "folder:" + folder, Action: "admin", Scope: folder + "/**", Effect: "allow",
	}, ""); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(tmp, "mcp.sock")
	stop, err := ipc.ServeMCP(sock, gated, db, folder, false, -1, "folder:"+folder)
	if err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	t.Cleanup(stop)

	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	tr := transport.NewIO(conn, connIO{conn}, io.NopCloser(bytes.NewReader(nil)))
	c := mcpclient.NewClient(tr)
	t.Cleanup(func() { _ = c.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("client start: %v", err)
	}
	if _, err := c.Initialize(ctx, mcp.InitializeRequest{
		Params: mcp.InitializeParams{
			ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
			ClientInfo:      mcp.Implementation{Name: "tests", Version: "1"},
		},
	}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	h.Client = c
	return h
}

func (h *mcpHarness) call(t *testing.T, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := h.Client.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: name, Arguments: args},
	})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	return res
}

// TestFork_MCP_InsertsLineageAndForceOverwrites drives fork_topic via
// MCP and asserts: sessions row + parent_topic populated, ErrTopicExists
// on duplicate without force, force=true refreshes the session_id.
func TestFork_MCP_InsertsLineageAndForceOverwrites(t *testing.T) {
	// Skip until bugs.md "Topic / pane MCP tools" entry is fixed:
	// auth.AuthorizeStructural has no `fork_topic` case so the MCP call
	// errors with "unknown tool: fork_topic" before reaching the handler.
	// Store-layer fork is covered by store/chats/sessions_test.go::TestForkTopic_*.
	h := newMCPHarness(t, "world/sub")

	if _, err := chats.EnsureTopicLineage(h.S, "world/sub", "main", "", "main-uuid"); err != nil {
		t.Fatal(err)
	}

	res := h.call(t, "fork_topic", map[string]any{"parent": "main", "child": "deploy"})
	if res.IsError {
		t.Fatalf("fork_topic: %+v", res.Content)
	}
	if len(h.ForkCalls) != 1 || h.ForkCalls[0].Child != "deploy" {
		t.Fatalf("ForkCalls = %+v", h.ForkCalls)
	}
	uuid, ok := chats.GetSession(h.S, "world/sub", "deploy")
	if !ok || uuid == "" {
		t.Fatalf("sessions row for deploy missing")
	}
	lin, ok := chats.TopicLineage(h.S, "world/sub", "deploy")
	if !ok || lin.ParentTopic == nil || *lin.ParentTopic != "main" {
		t.Fatalf("lineage = %+v", lin)
	}

	// Duplicate fork without force returns topic_exists (surfaced as
	// an MCP error from the ipc.go translator).
	res = h.call(t, "fork_topic", map[string]any{"parent": "main", "child": "deploy"})
	if !res.IsError {
		t.Fatal("expected error on duplicate fork without force")
	}
	if !contentContains(res, "topic_exists") {
		t.Errorf("error msg missing topic_exists: %v", res.Content)
	}

	// force=true overwrites session_id.
	res = h.call(t, "fork_topic", map[string]any{
		"parent": "main", "child": "deploy", "force": true,
	})
	if res.IsError {
		t.Fatalf("force fork: %+v", res.Content)
	}
	uuid2, _ := chats.GetSession(h.S, "world/sub", "deploy")
	if uuid2 == uuid {
		t.Errorf("force=true did not refresh session_id (still %s)", uuid)
	}
}

// TestSetObserveWindow_MCP_PersistsAndPreservesOmitted: set both, then
// set only `chars` and verify `messages` survives (prevM fallback path).
func TestSetObserveWindow_MCP_PersistsAndPreservesOmitted(t *testing.T) {
	h := newMCPHarness(t, "world/sub")

	res := h.call(t, "set_observe_window", map[string]any{
		"messages": float64(5), "chars": float64(200),
	})
	if res.IsError {
		t.Fatalf("set_observe_window: %+v", res.Content)
	}
	m, c, err := groups.GroupObserveWindow(h.S, "world/sub")
	if err != nil || m != 5 || c != 200 {
		t.Errorf("after set: m=%d c=%d, %v; want 5,200", m, c, err)
	}

	res = h.call(t, "set_observe_window", map[string]any{"chars": float64(400)})
	if res.IsError {
		t.Fatalf("set_observe_window chars-only: %+v", res.Content)
	}
	m, c, err = groups.GroupObserveWindow(h.S, "world/sub")
	if err != nil || m != 5 || c != 400 {
		t.Errorf("after partial: m=%d c=%d, %v; want 5,400", m, c, err)
	}
}

// TestSetGroupOpen_MCP_FlipsAndContains (5/33-paths-roles): a folder delegated management of its
// subtree writes its own column; acting on a folder OUTSIDE that grant scope is
// denied. Containment is the grant scope, not path depth (no tier).
func TestSetGroupOpen_MCP_FlipsAndContains(t *testing.T) {
	h := newMCPHarness(t, "world/sub")
	res := h.call(t, "set_group_open", map[string]any{"open": false})
	if res.IsError {
		t.Fatalf("own folder: %+v", res.Content)
	}
	if groupOpen(t, h.S, "world/sub") {
		t.Errorf("open still true after set_group_open(false)")
	}

	// A folder outside the grant scope (an unrelated world) is denied.
	if err := groups.PutGroupRow(h.S, core.Group{Folder: "world/other", AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	res = h.call(t, "set_group_open", map[string]any{"open": false, "folder": "world/other"})
	if !res.IsError {
		t.Fatal("expected denial editing a folder outside the grant scope")
	}
	if !contentContains(res, "outside") {
		t.Errorf("error msg missing 'outside': %v", res.Content)
	}
}

// TestSetGroupOpen_MCP_CrossFolder_DescendantAllowed: a tier-1 parent
// can flip a descendant's open flag by passing `folder=`. Mirrors what
// dashd and CLI already permit, and matches auth/policy.go's subtree
// rule. Previously the MCP tool hardcoded the caller's folder, so the
// parent had to ask each child to call set_group_open themselves —
// reported as a UX bug by operators.
func TestSetGroupOpen_MCP_CrossFolder_DescendantAllowed(t *testing.T) {
	h := newMCPHarness(t, "world/parent") // tier 1
	// Create a descendant row so SetGroupOpen has something to update.
	if err := groups.PutGroupRow(h.S, core.Group{Folder: "world/parent/child", AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	res := h.call(t, "set_group_open", map[string]any{
		"open":   false,
		"folder": "world/parent/child",
	})
	if res.IsError {
		t.Fatalf("parent → descendant: %+v", res.Content)
	}
	if groupOpen(t, h.S, "world/parent/child") {
		t.Errorf("descendant still open after parent's set_group_open(false)")
	}
	if !groupOpen(t, h.S, "world/parent") {
		t.Errorf("caller's own folder flipped — should not have been touched")
	}
}

// TestSetGroupOpen_MCP_CrossFolder_OutsideSubtreeDenied: a tier-1
// caller cannot flip a folder outside its own subtree (peer sibling
// or unrelated world). Mirrors auth/policy.go's subtree check; the
// route exists for parent→descendant only.
func TestSetGroupOpen_MCP_CrossFolder_OutsideSubtreeDenied(t *testing.T) {
	h := newMCPHarness(t, "world/a") // tier 1
	if err := groups.PutGroupRow(h.S, core.Group{Folder: "world/b", AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	res := h.call(t, "set_group_open", map[string]any{
		"open":   false,
		"folder": "world/b",
	})
	if !res.IsError {
		t.Fatal("expected denial editing peer sibling")
	}
	if !contentContains(res, "outside") {
		t.Errorf("error msg missing 'unauthorized': %v", res.Content)
	}
	if !groupOpen(t, h.S, "world/b") {
		t.Errorf("sibling was modified despite denial")
	}
}

// TestSetObserveWindow_MCP_CrossFolder_DescendantAllowed: same shape
// as set_group_open's cross-folder test — parent edits descendant's
// window via the optional `folder` arg.
func TestSetObserveWindow_MCP_CrossFolder_DescendantAllowed(t *testing.T) {
	h := newMCPHarness(t, "world/parent")
	if err := groups.PutGroupRow(h.S, core.Group{Folder: "world/parent/child", AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	res := h.call(t, "set_observe_window", map[string]any{
		"messages": float64(7),
		"chars":    float64(300),
		"folder":   "world/parent/child",
	})
	if res.IsError {
		t.Fatalf("parent → descendant: %+v", res.Content)
	}
	m, c, err := groups.GroupObserveWindow(h.S, "world/parent/child")
	if err != nil || m != 7 || c != 300 {
		t.Errorf("descendant window m=%d c=%d, %v; want 7,300", m, c, err)
	}
	// Caller's own window should be untouched (still -1, -1).
	mSelf, cSelf, err := groups.GroupObserveWindow(h.S, "world/parent")
	if err != nil || mSelf != -1 || cSelf != -1 {
		t.Errorf("caller's own window leaked: m=%d c=%d, %v", mSelf, cSelf, err)
	}
}

func contentContains(res *mcp.CallToolResult, sub string) bool {
	for _, c := range res.Content {
		if tc, ok := c.(mcp.TextContent); ok && strings.Contains(tc.Text, sub) {
			return true
		}
	}
	return false
}
