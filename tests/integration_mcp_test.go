// MCP tool-category coverage over the real ipc.ServeMCP socket. Each
// TestMCP_* boots a store + MCP server wired the way routd wires it, then
// drives one tool family over the wire and asserts both the MCP result and
// the resulting store state. The harness runs as folder "hq" (tier 0) so
// auth.AuthorizeStructural permits every action; per-tier denial is covered
// in topic_lineage_test.go.

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/routd"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/invites"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
)

type socialCall struct {
	JID, Target, Extra string
}

type aclCall struct {
	Principal, Scope, Action, Effect string
}

// fullMCPHarness wires every RoutdFns/StoreFns method the MCP tools under
// test need, capturing social/ACL calls for assertion.
type fullMCPHarness struct {
	S      *store.Store
	Client *mcpclient.Client
	Folder string

	LikeCalls   []socialCall
	DeleteCalls []socialCall
	EditCalls   []socialCall
	GrantCalls  []aclCall
	RevokeCalls []aclCall
}

// newFullMCPHarness builds the whole ipc tool surface over ONE store. The tools
// it wires span two owner databases — reply/send/fork read routd.db, invite_create
// and invite_list read onbod.db — and only the frozen pre-split chain carries both
// sets of tables in one file. onbod embeds and migrates its own chain from
// `package main`, so a test outside onbod cannot build the invites table at all;
// splitting this harness across two stores is what would let it leave the frozen
// schema.
func newFullMCPHarness(t *testing.T, folder string) *fullMCPHarness {
	t.Helper()
	tmp := t.TempDir()
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	h := &fullMCPHarness{S: s, Folder: folder}
	if err := groups.PutGroupRow(s, core.Group{Folder: folder, AddedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	defaultFolder := func(jid string) string {
		if jid == "" {
			return ""
		}
		return folder
	}

	gated := ipc.RoutdFns{
		Like: func(jid, target, reaction string) error {
			h.LikeCalls = append(h.LikeCalls, socialCall{jid, target, reaction})
			return nil
		},
		Delete: func(jid, target string) error {
			h.DeleteCalls = append(h.DeleteCalls, socialCall{jid, target, ""})
			return nil
		},
		Edit: func(jid, target, content string) error {
			h.EditCalls = append(h.EditCalls, socialCall{jid, target, content})
			return nil
		},
		CreateInvite: func(targetGlob, _ string, maxUses int, expiresAt *time.Time) (ipc.InviteInfo, error) {
			inv, rawToken, err := invites.CreateInvite(s, targetGlob, "agent:"+folder, maxUses, expiresAt)
			if err != nil {
				return ipc.InviteInfo{}, err
			}
			info := inviteToInfo(inv)
			info.Token = rawToken
			return info, nil
		},
		ListInvites: func(issuedBy string) ([]ipc.InviteInfo, error) {
			invs, err := invites.ListInvites(s, issuedBy)
			if err != nil {
				return nil, err
			}
			out := make([]ipc.InviteInfo, len(invs))
			for i := range invs {
				out[i] = inviteToInfo(&invs[i])
			}
			return out, nil
		},
		RevokeInvite:       func(ref string) error { return invites.RevokeInviteByRef(s, ref) },
		AddGroupWatcher:    func(observer, source string) error { return groups.AddGroupWatcher(s, observer, source) },
		RemoveGroupWatcher: func(observer, source string) error { return groups.RemoveGroupWatcher(s, observer, source) },
	}

	db := ipc.StoreFns{
		PutMessage:          func(m core.Message) error { return messages.PutMessage(s, m) },
		DefaultFolderForJID: defaultFolder,
		GetTask:             func(id string) (core.Task, bool) { return tasks.GetTask(s, id) },
		ListTasks:           func(folder string, isRoot bool) []core.Task { return tasks.ListTasks(s, folder, isRoot) },
		MessagesBefore: func(jid string, before time.Time, limit int) ([]core.Message, error) {
			return messages.MessagesBefore(s, jid, before, limit)
		},
		MessagesByThread: func(jid, topic string, before time.Time, limit int) ([]core.Message, error) {
			return messages.MessagesByThread(s, jid, topic, before, limit)
		},
		FindMessages: routd.OpenOver(s.Obj()).FindMessages,
	}

	sock := filepath.Join(tmp, "mcp.sock")
	stop, err := ipc.ServeMCP(sock, gated, db, folder, true, -1, "")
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

// inviteToInfo maps a store row (no raw-token field, I1) to the wire DTO.
// Token stays unset here — the Create closure fills it in from the raw
// bearer CreateInvite returns separately; a row read back via ListInvites
// never has one to fill.
func inviteToInfo(inv *invites.Invite) ipc.InviteInfo {
	return ipc.InviteInfo{
		Ref:         inv.Ref,
		TargetGlob:  inv.TargetGlob,
		IssuedBySub: inv.IssuedBySub,
		IssuedAt:    inv.IssuedAt, ExpiresAt: inv.ExpiresAt,
		MaxUses: inv.MaxUses, UsedCount: inv.UsedCount,
	}
}

// firstJSONString decodes the first TextContent as a JSON object and returns
// field key as a string. Used to recover a value (like invite_create's raw
// token) that a read surface never round-trips — it exists only in this one
// response.
func firstJSONString(t *testing.T, res *mcp.CallToolResult, key string) string {
	t.Helper()
	for _, c := range res.Content {
		tc, ok := c.(mcp.TextContent)
		if !ok {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(tc.Text), &m); err != nil {
			continue
		}
		if v, ok := m[key].(string); ok {
			return v
		}
	}
	t.Fatalf("no JSON field %q in tool result: %v", key, res.Content)
	return ""
}

func (h *fullMCPHarness) call(t *testing.T, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := h.Client.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: name, Arguments: args},
	})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s returned error: %v", name, res.Content)
	}
	return res
}

func TestMCP_SocialActions(t *testing.T) {
	h := newFullMCPHarness(t, "hq")

	t.Run("like", func(t *testing.T) {
		h.call(t, "like", map[string]any{
			"chatJid": "telegram:42", "targetId": "m1", "reaction": "👍",
		})
		if len(h.LikeCalls) != 1 || h.LikeCalls[0].Extra != "👍" {
			t.Fatalf("LikeCalls = %+v", h.LikeCalls)
		}
	})

	t.Run("delete", func(t *testing.T) {
		h.call(t, "delete", map[string]any{"chatJid": "telegram:42", "targetId": "m1"})
		if len(h.DeleteCalls) != 1 || h.DeleteCalls[0].Target != "m1" {
			t.Fatalf("DeleteCalls = %+v", h.DeleteCalls)
		}
	})

	t.Run("edit", func(t *testing.T) {
		h.call(t, "edit", map[string]any{
			"chatJid": "telegram:42", "targetId": "m1", "content": "new",
		})
		if len(h.EditCalls) != 1 || h.EditCalls[0].Extra != "new" {
			t.Fatalf("EditCalls = %+v", h.EditCalls)
		}
	})
}

// Route management (add_route/list_routes/delete_route) moved from the ipc
// ServeMCP surface to the routd routes resreg seam (resreg/README.md); parity is covered
// by routd/routes_resource_test.go. This ipc-level harness no longer serves them.

func TestMCP_InviteTools(t *testing.T) {
	h := newFullMCPHarness(t, "hq")
	var token string

	t.Run("invite_create", func(t *testing.T) {
		res := h.call(t, "invite_create", map[string]any{
			"target_glob": "hq/sub", "max_uses": float64(1),
		})
		if !contentContains(res, "token") {
			t.Fatalf("invite_create missing token: %v", res.Content)
		}
		// The raw bearer is shown ONLY in the create response (I1: the DB
		// stores just its hash) — read it from the tool result, not the store.
		token = firstJSONString(t, res, "token")
		if token == "" {
			t.Fatalf("invite_create returned an empty token: %v", res.Content)
		}
		invs, err := invites.ListInvites(h.S, "agent:hq")
		if err != nil || len(invs) != 1 {
			t.Fatalf("invite not persisted: invs=%+v err=%v", invs, err)
		}
		if invs[0].Ref != schema.TokenRef(token) {
			t.Fatalf("persisted ref %q != TokenRef(created token)", invs[0].Ref)
		}
	})

	// invite_list identifies the invite by ref; the bearer was shown once at
	// create and is not readable back on any surface.
	t.Run("invite_list", func(t *testing.T) {
		res := h.call(t, "invite_list", nil)
		if !contentContains(res, schema.TokenRef(token)) {
			t.Fatalf("invite_list missing created invite ref: %v", res.Content)
		}
		if contentContains(res, token) {
			t.Fatalf("invite_list leaked the bearer %q: %v", token, res.Content)
		}
	})

	t.Run("invite_revoke", func(t *testing.T) {
		h.call(t, "invite_revoke", map[string]any{"ref": schema.TokenRef(token)})
		invs, _ := invites.ListInvites(h.S, "agent:hq")
		if len(invs) != 0 {
			t.Fatalf("invite still present after revoke: %+v", invs)
		}
	})
}

func TestMCP_FindMessagesEmpty(t *testing.T) {
	h := newFullMCPHarness(t, "hq")
	res := h.call(t, "find_messages", map[string]any{"query": "absent"})
	if res.IsError || !contentContains(res, `"messages":[]`) {
		t.Fatalf("empty search result: %v", res.Content)
	}
}

func TestMCP_MessageInspection(t *testing.T) {
	h := newFullMCPHarness(t, "hq")
	if err := messages.PutMessage(h.S, core.Message{
		ID: "m1", ChatJID: "telegram:42", Sender: "u1", Name: "U1",
		Content: "hello world", Timestamp: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("inspect_messages", func(t *testing.T) {
		res := h.call(t, "inspect_messages", map[string]any{
			"chat_jid": "telegram:42", "limit": float64(10),
		})
		if !contentContains(res, "hello world") {
			t.Fatalf("inspect_messages missing seeded row: %v", res.Content)
		}
	})

	t.Run("find_messages", func(t *testing.T) {
		res := h.call(t, "find_messages", map[string]any{
			"query": "hello", "scope": "telegram:42", "limit": float64(5),
		})
		if res.IsError || !contentContains(res, "«hello» world") ||
			!contentContains(res, `"complete":true`) {
			t.Fatalf("find_messages did not find the seeded row: %v", res.Content)
		}
	})
}

// web_route MCP tools moved to routd's resreg resource (resreg/README.md);
// coverage lives in routd/web_routes_resource_test.go (real socket + seam).

func TestMCP_GroupObservation(t *testing.T) {
	h := newFullMCPHarness(t, "hq")

	t.Run("observe_group", func(t *testing.T) {
		h.call(t, "observe_group", map[string]any{"source": "world/other"})
		got := groups.WatchedSources(h.S, "hq")
		if len(got) != 1 || got[0] != "world/other" {
			t.Fatalf("WatchedSources = %+v", got)
		}
	})

	t.Run("unobserve_group", func(t *testing.T) {
		h.call(t, "unobserve_group", map[string]any{"source": "world/other"})
		if len(groups.WatchedSources(h.S, "hq")) != 0 {
			t.Fatalf("watcher still present: %+v", groups.WatchedSources(h.S, "hq"))
		}
	})
}
