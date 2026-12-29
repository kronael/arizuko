package routd

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/turns"
)

// lastAck returns the text of the most recent ack/Send delivered to the chat.
func lastAck(t *testing.T, dl *recChannel) string {
	t.Helper()
	if len(dl.sends) == 0 {
		t.Fatal("no ack delivered")
	}
	return dl.sends[len(dl.sends)-1].text
}

// drive runs one inbound through the steer layer (the slash-command path is
// inside steer → handleCommand). Returns whether the message was consumed.
func steerOne(l *Loop, chatJID, folder, content string) bool {
	return steerAs(l, chatJID, folder, "u", content)
}

// steerAs is steerOne with the sender named — the operator gate reads it, so a
// test about WHO was refused has to set it.
func steerAs(l *Loop, chatJID, folder, sender, content string) bool {
	return l.steer(chatJID, core.Message{
		ChatJID: chatJID, Sender: sender, Content: content, Timestamp: time.Now().UTC(),
	}, folder, false)
}

// TestCmdChatID: /chatid acks the chat jid verbatim (gated cmdChatID).
func TestCmdChatID(t *testing.T) {
	_, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	if !steerOne(loop, "tg:42", "demo", "/chatid") {
		t.Fatal("/chatid not consumed")
	}
	if got := lastAck(t, dl); got != "tg:42" {
		t.Fatalf("/chatid ack=%q want tg:42", got)
	}
}

// TestRouteMissChatID: /chatid answers on an UNROUTED chat too — the exact
// case a new user needs it for (self-reporting their JID for onboarding).
// Steer never runs on a miss, so routeMiss carries the intercept; the miss
// still queues onboarding (the /chatid is a first contact like any other).
func TestRouteMissChatID(t *testing.T) {
	db := memDB(t)
	loop := NewLoop(db, nopRunner{}, LoopConfig{OnboardingEnabled: true})
	loop.StopQueue()
	fo := &fakeOnbod{}
	loop.SetOnbodClient(fo)
	dl := &recChannel{}
	loop.channels = dl
	_ = db.PutMessage(core.Message{ID: "c1", ChatJID: "telegram:group/999", Sender: "u",
		Content: "/chatid", Timestamp: time.Now().UTC(), Verb: "message"})

	if err := loop.processGroupMessages("telegram:group/999"); err != nil {
		t.Fatalf("process: %v", err)
	}
	if got := lastAck(t, dl); got != "telegram:group/999" {
		t.Fatalf("route-miss /chatid ack=%q want the jid", got)
	}
	if len(fo.onboarded) != 1 || fo.onboarded[0] != "telegram:group/999" {
		t.Fatalf("route-miss /chatid skipped onboarding: %v", fo.onboarded)
	}
	if db.GetAgentCursor("telegram:group/999") == "" {
		t.Fatal("route-miss /chatid did not advance cursor")
	}
}

// TestCmdPing: /ping reports group, session prefix, active-run count, and group
// count in gated's exact format (gateway.cmdPing).
func TestCmdPing(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = chats.SetSession(db.Store, "demo", "", "sessionABCDEF")
	if !steerOne(loop, "web:demo", "demo", "/ping") {
		t.Fatal("/ping not consumed")
	}
	want := "pong\ngroup: demo\nsession: sessionA\nactive turns: 0\nregistered groups: 1"
	if got := lastAck(t, dl); got != want {
		t.Fatalf("/ping ack=%q want %q", got, want)
	}
}

// TestCmdPingNoSession: a folder without a session reports "session: none".
func TestCmdPingNoSession(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = steerOne(loop, "web:demo", "demo", "/ping")
	if !strings.Contains(lastAck(t, dl), "session: none") {
		t.Fatalf("/ping ack=%q want session: none", lastAck(t, dl))
	}
}

// TestCmdStop: /stop with no live run acks gated's exact "no active" message.
// The default recRunner is not a RunStopper, so cmdStop reports no-active —
// identical to runed answering killed:false.
func TestCmdStop(t *testing.T) {
	_, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	if !steerOne(loop, "tg:1", "demo", "/stop") {
		t.Fatal("/stop not consumed")
	}
	if got := lastAck(t, dl); got != "No active turn for this chat." {
		t.Fatalf("/stop ack=%q", got)
	}
}

// stopRunner is a Runner that also satisfies RunStopper: StopFolder records the
// asked folder and returns a canned outcome (the runed stop-by-folder RPC).
type stopRunner struct {
	recRunner
	folder string
	resp   runedv1.StopRunResponse
}

func (r *stopRunner) StopFolder(_ context.Context, folder, _ string) (runedv1.StopRunResponse, error) {
	r.folder = folder
	return r.resp, nil
}

// TestCmdStopKillsViaRuned: /stop asks runed to kill the resolved folder's live
// run (POST /v1/runs/stop) and, on killed:true, acks gated's "Turn stopped."
func TestCmdStopKillsViaRuned(t *testing.T) {
	db := memDB(t)
	sr := &stopRunner{resp: runedv1.StopRunResponse{Killed: true}}
	loop := NewLoop(db, sr, LoopConfig{})
	loop.StopQueue()
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	if _, err := turns.OpenTurnContext(db.Store, "t1", "demo", "", "tg:1", "u", "", nil); err != nil {
		t.Fatal(err)
	}

	if !steerOne(loop, "tg:1", "demo", "/stop") {
		t.Fatal("/stop not consumed")
	}
	if sr.folder != "demo" {
		t.Fatalf("runed asked to stop folder %q want demo", sr.folder)
	}
	if got := lastAck(t, dl); got != "Turn stopped." {
		t.Fatalf("/stop ack=%q want Container stopped.", got)
	}
}

// TestCmdStopWithoutTurnLeavesRuned: a conversation with no turn on record has
// nothing to stop, so runed is not asked and the answer is the no-active text.
func TestCmdStopWithoutTurnLeavesRuned(t *testing.T) {
	db := memDB(t)
	sr := &stopRunner{resp: runedv1.StopRunResponse{Killed: true}}
	loop := NewLoop(db, sr, LoopConfig{})
	loop.StopQueue()
	dl := &recChannel{}
	loop.channels = dl

	_ = steerOne(loop, "tg:1", "demo", "/stop")
	if sr.folder != "" {
		t.Fatalf("runed asked to stop folder %q, want no request", sr.folder)
	}
	if got := lastAck(t, dl); got != "No active turn for this chat." {
		t.Fatalf("/stop ack=%q want no-active", got)
	}
}

// TestCmdStatusOperatorOnly: /status from an operator (a `**` holder — here the
// steerOne sender "u" made a role:operator member) reports the instance counts
// in gated's exact format. Instance-wide visibility is an operator privilege,
// not a folder position.
func TestCmdStatusOperatorOnly(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = addMembership(db, "u", "role:operator", "test")
	if !steerOne(loop, "web:demo", "demo", "/status") {
		t.Fatal("/status not consumed")
	}
	want := "status\nchannels: 0\ngroups: 1\nactive turns: 0\nerrored chats: 0\nactive tasks: 0"
	if got := lastAck(t, dl); got != want {
		t.Fatalf("/status ack=%q want %q", got, want)
	}
}

// TestCmdStatusErroredCount: a chat flagged errored shows in /status counts.
func TestCmdStatusErroredCount(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = addMembership(db, "u", "role:operator", "test")
	_ = chats.MarkChatErrored(db.Store, "tg:99")
	_ = steerOne(loop, "web:demo", "demo", "/status")
	if !strings.Contains(lastAck(t, dl), "errored chats: 1") {
		t.Fatalf("/status ack=%q want errored chats: 1", lastAck(t, dl))
	}
}

// TestCmdStatusPermissionDenied: a non-operator (a bare top-level world is a
// tenant now, not root) is denied.
func TestCmdStatusPermissionDenied(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "root/child"})
	_ = steerOne(loop, "web:root/child", "root/child", "/status")
	if got := lastAck(t, dl); got != `Permission denied: /status requires an operator grant (**); "u" has none.` {
		t.Fatalf("/status non-operator ack=%q", got)
	}
}

// TestCmdRootUsage: an operator's bare /root prompts usage (gateway.cmdRoot).
func TestCmdRootUsage(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "root/eng"})
	_ = addMembership(db, "u", "role:operator", "test")
	_ = steerOne(loop, "web:root/eng", "root/eng", "/root")
	if got := lastAck(t, dl); got != "Usage: /root <message>" {
		t.Fatalf("/root ack=%q", got)
	}
}

// TestCmdRootDeniedNonOperator: /root from a non-operator is denied outright —
// NO silent downgrade. Root is obtainable only by a `**` holder.
func TestCmdRootDeniedNonOperator(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	if !steerOne(loop, "web:demo", "demo", "/root do a thing") {
		t.Fatal("/root not consumed")
	}
	if got := lastAck(t, dl); !strings.Contains(got, "operator grant") {
		t.Fatalf("non-operator /root ack=%q want operator-denial", got)
	}
	// No message was re-injected — the turn was refused, not downgraded.
	if msgs, _ := messages.MessagesSince(db.Store, "web:demo", time.Time{}); len(msgs) != 0 {
		t.Fatalf("non-operator /root re-injected %d messages, want 0", len(msgs))
	}
}

// TestOperatorDenialNamesTheSender: every operator-only slash command names, in
// the chat, the principal string its gate tested — the sloth shape, where the
// `role:operator` edge holds one Telegram id and the person typing carries
// another. Without the name the refusal reads as "the platform refuses
// everybody" and cannot be compared against the acl table: the operator there
// retried `/root` on three days across five weeks and the agent, which never
// sees a steered command, published the opposite cause in the chat (BUGS L333).
func TestOperatorDenialNamesTheSender(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	// The grant names the WRONG platform id — a real, live principal, just not
	// the one that talks here. This is what an operator cannot see from the chat.
	_ = addMembership(db, "telegram:user/1183985669", "role:operator", "test")

	const chat = "telegram:group/5069669817"
	for _, tc := range []struct{ cmd, want string }{
		{"/root do a thing", `Permission denied: /root requires an operator grant (**); "telegram:user/1112184352" has none.`},
		{"/status", `Permission denied: /status requires an operator grant (**); "telegram:user/1112184352" has none.`},
		{"/invite", `Permission denied: /invite requires an operator grant (**); "telegram:user/1112184352" has none.`},
		{"/gate list", `Permission denied: /gate requires an operator grant (**); "telegram:user/1112184352" has none.`},
	} {
		if !steerAs(loop, chat, "demo", "telegram:user/1112184352", tc.cmd) {
			t.Fatalf("%s not consumed", tc.cmd)
		}
		if got := lastAck(t, dl); got != tc.want {
			t.Errorf("%s ack=%q want %q", tc.cmd, got, tc.want)
		}
	}
	// The granted id passes the same gate in the same chat — the denial is about
	// the principal, not about the commands being off.
	if !steerAs(loop, chat, "demo", "telegram:user/1183985669", "/root do a thing") {
		t.Fatal("granted /root not consumed")
	}
	msgs, _ := messages.MessagesSince(db.Store, chat, time.Time{})
	if len(msgs) != 1 || msgs[0].Content != "do a thing" {
		t.Fatalf("granted /root re-injected %+v, want one row content=do a thing", msgs)
	}
}

// TestCmdRootElevates: an operator's /root re-injects the instruction in place
// and registers the message for elevation, so the ensuing turn spawns root.
func TestCmdRootElevates(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = addMembership(db, "u", "role:operator", "test")
	if !steerOne(loop, "web:demo", "demo", "/root escalate this") {
		t.Fatal("/root not consumed")
	}
	msgs, _ := messages.MessagesSince(db.Store, "web:demo", time.Time{})
	if len(msgs) != 1 {
		t.Fatalf("re-injected rows=%d want 1", len(msgs))
	}
	if msgs[0].Content != "escalate this" {
		t.Fatalf("re-injected row=%+v want content=escalate this", msgs[0])
	}
	if _, ok := loop.pendingElevation.Load(msgs[0].ID); !ok {
		t.Fatal("re-injected message not registered for elevation")
	}
}

// A /root typed inside a thread is answered inside that thread.
func TestCmdRootKeepsTheThread(t *testing.T) {
	db, loop, _ := recLoop(t)
	loop.channels = &recChannel{}
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = addMembership(db, "u", "role:operator", "test")
	loop.steer("discord:g/c", core.Message{ChatJID: "discord:g/c", Sender: "u", Content: "/root fix it",
		Topic: "th-9", Timestamp: time.Now().UTC()}, "demo", false)
	msgs, _ := messages.MessagesSince(db.Store, "discord:g/c", time.Time{})
	if len(msgs) != 1 || msgs[0].Topic != "th-9" {
		t.Fatalf("re-injected rows = %+v, want one in th-9", msgs)
	}
}

// TestWorkerSteersRootCommand: the queue worker path (processGroupMessages) —
// what adapter ingest enqueues into directly (server.go handleInbound) —
// intercepts /root itself. Before the fix steering lived only in the pollOnce
// backstop, so an ingest-enqueued "/root …" raced past it and ran as a plain
// UNELEVATED turn with the literal /root text (marinade atlas, 2026-07-16).
// The consumed command spawns no run; the re-injected instruction runs
// elevated on the next worker pass.
func TestWorkerSteersRootCommand(t *testing.T) {
	db, loop, rr := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	_ = addMembership(db, "u", "role:operator", "test")
	_ = db.PutMessage(core.Message{ID: "m1", ChatJID: "web:demo", Sender: "u",
		Content: "/root mint the token", Timestamp: time.Now().UTC()})

	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatalf("process /root: %v", err)
	}
	if len(rr.runs) != 0 {
		t.Fatalf("raw /root reached a turn unsteered: %+v", rr.runs)
	}
	msgs, err := messages.NewMessagesForChat(context.Background(), db.Store, "web:demo", db.GetAgentCursor("web:demo"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Content != "mint the token" {
		t.Fatalf("re-injected batch=%+v want one row with the /root arg", msgs)
	}
	if _, ok := loop.pendingElevation.Load(msgs[0].ID); !ok {
		t.Fatal("re-injected message not registered for elevation")
	}

	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatalf("process injected: %v", err)
	}
	if len(rr.runs) != 1 || !rr.runs[0].elevated {
		t.Fatalf("injected instruction runs=%+v want exactly one ELEVATED run", rr.runs)
	}
}

// TestCmdInviteFederation: /invite is operator-gated (`**`), enforces the arg
// shape, then reports the onbod federation gap (routd cannot mint invites).
func TestCmdInviteFederation(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "root"})

	// non-operator → denied.
	_ = steerOne(loop, "web:root", "root", "/invite")
	if got := lastAck(t, dl); got != `Permission denied: /invite requires an operator grant (**); "u" has none.` {
		t.Fatalf("/invite non-operator ack=%q", got)
	}
	_ = addMembership(db, "u", "role:operator", "test")
	// bad arg → gated's usage message.
	_ = steerOne(loop, "web:root", "root", "/invite zero")
	if got := lastAck(t, dl); got != "Usage: /invite [max_uses]" {
		t.Fatalf("/invite bad-arg ack=%q", got)
	}
	// operator + ok → federation notice (not silently dropped).
	_ = steerOne(loop, "web:root", "root", "/invite")
	if !strings.Contains(lastAck(t, dl), "onbod") {
		t.Fatalf("/invite operator ack=%q want onbod federation note", lastAck(t, dl))
	}
}

// TestCmdGateFederation: /gate is operator-gated (`**`), enforces the subcommand
// shape, then reports the onbod federation gap.
func TestCmdGateFederation(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "root"})

	_ = steerOne(loop, "web:root", "root", "/gate list")
	if got := lastAck(t, dl); got != `Permission denied: /gate requires an operator grant (**); "u" has none.` {
		t.Fatalf("/gate non-operator ack=%q", got)
	}
	_ = addMembership(db, "u", "role:operator", "test")
	_ = steerOne(loop, "web:root", "root", "/gate bogus")
	if got := lastAck(t, dl); got != "Usage: /gate [list|add|rm|enable|disable]" {
		t.Fatalf("/gate bad-subcmd ack=%q", got)
	}
	_ = steerOne(loop, "web:root", "root", "/gate list")
	if !strings.Contains(lastAck(t, dl), "onbod") {
		t.Fatalf("/gate list ack=%q want onbod federation note", lastAck(t, dl))
	}
}

// fakeOnbod records calls and returns canned results for the /invite + /gate
// federation tests (the production OnbodClient is httpOnbod against onbod).
type fakeOnbod struct {
	created   []string         // target globs passed to CreateInvite
	listed    []ipc.InviteInfo // canned ListInvites result
	revoked   []string         // tokens passed to RevokeInvite
	onboarded []string         // jids passed to InsertOnboarding
	insertErr error            // forced InsertOnboarding failure (fail-loud tests)
	gates     []GateRow
	putCalls  []string // "gate=N"
	rmCalls   []string
	enCalls   []string // "gate=true|false"
}

func (f *fakeOnbod) CreateInvite(targetGlob, issuedBySub string, maxUses int, expiresAt *time.Time) (ipc.InviteInfo, error) {
	f.created = append(f.created, targetGlob)
	return ipc.InviteInfo{Token: "tok-123", TargetGlob: targetGlob, IssuedBySub: issuedBySub, MaxUses: maxUses, ExpiresAt: expiresAt}, nil
}
func (f *fakeOnbod) InviteOnboarding(jid, targetGlob, issuedBySub string, _ *time.Time) (ipc.InviteInfo, error) {
	f.created = append(f.created, jid+" "+targetGlob)
	return ipc.InviteInfo{Ref: "ref-chat", TargetGlob: targetGlob, IssuedBySub: issuedBySub, AcceptURL: "https://demo.example/invite/tok-chat"}, nil
}
func (f *fakeOnbod) ListInvites(issuedBy string) ([]ipc.InviteInfo, error) {
	var out []ipc.InviteInfo
	for _, inv := range f.listed {
		if issuedBy == "" || inv.IssuedBySub == "" || inv.IssuedBySub == issuedBy {
			out = append(out, inv)
		}
	}
	return out, nil
}
func (f *fakeOnbod) RevokeInviteByRef(ref string) error {
	f.revoked = append(f.revoked, ref)
	return nil
}
func (f *fakeOnbod) InsertOnboarding(jid, sender string) (bool, error) {
	if f.insertErr != nil {
		return false, f.insertErr
	}
	for _, j := range f.onboarded {
		if j == jid {
			return false, nil
		}
	}
	f.onboarded = append(f.onboarded, jid)
	return true, nil
}
func (f *fakeOnbod) ListGates() ([]GateRow, error) { return f.gates, nil }
func (f *fakeOnbod) PutGate(gate string, n int) error {
	f.putCalls = append(f.putCalls, gate)
	return nil
}
func (f *fakeOnbod) DeleteGate(gate string) error {
	f.rmCalls = append(f.rmCalls, gate)
	return nil
}
func (f *fakeOnbod) EnableGate(gate string, enabled bool) error {
	f.enCalls = append(f.enCalls, gate)
	return nil
}

// TestCmdInviteFederated: with an onbod client wired, /invite mints via onbod
// and acks the token (no stub text). The target glob is "<root>/" so the
// redeemer picks a username under root.
func TestCmdInviteFederated(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	fo := &fakeOnbod{}
	loop.SetOnbodClient(fo)
	loop.webHost = "demo.example"
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "root"})
	_ = addMembership(db, "u", "role:operator", "test")

	_ = steerOne(loop, "web:root", "root", "/invite 5")
	if len(fo.created) != 1 || fo.created[0] != "root/" {
		t.Fatalf("CreateInvite calls = %v, want [root/]", fo.created)
	}
	if got, want := lastAck(t, dl), "Invite to a new group under root, for 5 use(s): https://demo.example/invite/tok-123"; got != want {
		t.Fatalf("/invite ack=%q want %q", got, want)
	}
}

// TestCmdGateFederated: with an onbod client wired, /gate list/add/rm/enable
// reach onbod and ack the real result (no stub text).
func TestCmdGateFederated(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	fo := &fakeOnbod{gates: []GateRow{{Gate: "*", LimitPerDay: 10, Enabled: true}}}
	loop.SetOnbodClient(fo)
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "root"})
	_ = addMembership(db, "u", "role:operator", "test")

	_ = steerOne(loop, "web:root", "root", "/gate list")
	if got := lastAck(t, dl); !strings.Contains(got, "* 10/day enabled") {
		t.Fatalf("/gate list ack=%q want the gate row", got)
	}
	_ = steerOne(loop, "web:root", "root", "/gate add github:org=acme 25")
	if len(fo.putCalls) != 1 || fo.putCalls[0] != "github:org=acme" {
		t.Fatalf("PutGate calls = %v", fo.putCalls)
	}
	_ = steerOne(loop, "web:root", "root", "/gate disable github:org=acme")
	if len(fo.enCalls) != 1 {
		t.Fatalf("EnableGate calls = %v", fo.enCalls)
	}
	_ = steerOne(loop, "web:root", "root", "/gate rm github:org=acme")
	if len(fo.rmCalls) != 1 {
		t.Fatalf("DeleteGate calls = %v", fo.rmCalls)
	}
	// unknown subcommand still gets the usage line, even with onbod wired.
	_ = steerOne(loop, "web:root", "root", "/gate bogus")
	if got := lastAck(t, dl); got != "Usage: /gate [list|add|rm|enable|disable]" {
		t.Fatalf("/gate bogus ack=%q", got)
	}
}

// TestCmdApproveReject: a caller holding no admin on the held call's folder
// cannot resolve it (template/web/pub/arizuko/reference/grants.html), and is told which folder refused. The command
// is still CONSUMED, so a denial never leaks to the agent as a user message.
func TestCmdApproveReject(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	if err := db.PutPendingAction(PendingAction{
		ID: "a1", GroupFolder: "demo", Tool: "mcp:delete",
	}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"/approve a1", "/reject a1"} {
		if !steerOne(loop, "tg:1", "demo", cmd) {
			t.Fatalf("%s not consumed", cmd)
		}
		got := lastAck(t, dl)
		if !strings.Contains(got, "not permitted") || !strings.Contains(got, `"demo"`) {
			t.Fatalf("%s ack=%q, want a refusal naming the folder", cmd, got)
		}
	}
	if row, _ := pendingActionRow(db, "a1"); row.Status != PendingHeld {
		t.Fatalf("status = %q, want still held", row.Status)
	}
}

// TestCmdApproveOperatorResolves: an operator's /approve moves the row and
// enqueues the folder, so the ORIGINAL agent re-issues the call in its own turn.
func TestCmdApproveOperatorResolves(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	if err := addMembership(db, "u", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.PutPendingAction(PendingAction{
		ID: "a1", GroupFolder: "root", Tool: "mcp:delete",
		Args: `{"target":"prod"}`,
	}); err != nil {
		t.Fatal(err)
	}
	if !steerOne(loop, "tg:1", "demo", "/approve a1 looks fine") {
		t.Fatal("/approve not consumed")
	}
	row, _ := pendingActionRow(db, "a1")
	if row.Status != PendingApproved {
		t.Fatalf("status = %q, want approved", row.Status)
	}
	if row.ReviewedBy != "u" || row.ReviewerNote != "looks fine" {
		t.Fatalf("reviewer not recorded: %+v", row)
	}
}

// TestCmdApproveFromAnotherChatWakesNobody: the verdict is delivered by the row
// the agent is suspended on, never by a message, so an approval typed in some
// other chat resolves the call and leaves BOTH chats silent. A verdict that
// wrote a message woke a folder that was not waiting while the folder that was
// stayed asleep (BUGS J5); nothing can do that now because nothing is written.
func TestCmdApproveFromAnotherChatWakesNobody(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	if err := addMembership(db, "u", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.PutPendingAction(PendingAction{
		ID: "a1", GroupFolder: "demo", Tool: "send_file", ChatJID: "tg:held",
		Args: `{"path":"/x"}`,
	}); err != nil {
		t.Fatal(err)
	}
	// The verdict arrives in tg:other — a different chat.
	if !steerOne(loop, "tg:other", "demo", "/approve a1") {
		t.Fatal("/approve not consumed")
	}
	if row, _ := pendingActionRow(db, "a1"); row.Status != PendingApproved {
		t.Fatalf("status = %q, want approved — the verdict is the row's", row.Status)
	}
	for _, jid := range []string{"tg:held", "tg:other"} {
		for _, m := range chatMessages(t, db, jid) {
			if !m.BotMsg {
				t.Fatalf("the verdict wrote %q into %s; nothing may be woken", m.Content, jid)
			}
		}
	}
}

// TestCmdApproveUnknownIDFailsLoudly: approving an id that does not exist
// reports the failure rather than acking success into the operator's chat.
func TestCmdApproveUnknownIDFailsLoudly(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	if err := addMembership(db, "u", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	_ = steerOne(loop, "tg:1", "demo", "/approve nope")
	if got := lastAck(t, dl); !strings.Contains(got, "no pending action") {
		t.Fatalf("ack=%q, want a loud failure", got)
	}
}

// TestDelegateToMissingFolderFailsLoudly: delegating to a folder that does not
// exist creates nothing and reports back into the originating chat, naming the
// missing folder AND register_group — routing consumed the message, so a silent
// drop would swallow it. No parent, no prototype/ dir and no config ever
// auto-creates a group.
func TestDelegateToMissingFolderFailsLoudly(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "root"})

	loop.delegate("root/ghost", "do the thing", "tg:1")

	if db.GroupExists("root/ghost") {
		t.Fatal("delegation auto-created a group; groups are created explicitly")
	}
	if routes, _ := routes.RouteTable(db.Store); len(routes) != 0 {
		t.Fatalf("delegation added routes for a missing folder: %+v", routes)
	}
	if msgs, _ := messages.MessagesSince(db.Store, "root/ghost", time.Time{}); len(msgs) != 0 {
		t.Fatalf("delegation row landed on a non-existent folder: %+v", msgs)
	}
	got := lastAck(t, dl)
	for _, want := range []string{"root/ghost", "register_group"} {
		if !strings.Contains(got, want) {
			t.Errorf("delegation failure ack = %q, must name %q so the agent knows what to do", got, want)
		}
	}
}

// TestDelegateToExistingChildStillWorks: the shape live instances already have —
// an ordinary child group with an ordinary room= route — routes and delegates
// exactly as before the auto-spawn removal.
func TestDelegateToExistingChildStillWorks(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "rhias"})
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "rhias/nemo"})
	if _, err := routes.PutRouteRow(db.Store, core.Route{Seq: 0, Match: "room=" + core.JidRoom("tg:555"), Target: "rhias/nemo"}); err != nil {
		t.Fatal(err)
	}

	loop.delegate("rhias/nemo", "do the thing", "tg:555")

	msgs, _ := messages.MessagesSince(db.Store, "rhias/nemo", time.Time{})
	if len(msgs) != 1 || msgs[0].Content != "do the thing" || msgs[0].ForwardedFrom != "tg:555" {
		t.Fatalf("delegation row=%+v want content=do the thing from tg:555", msgs)
	}
	if len(dl.sends) != 0 {
		t.Fatalf("a successful delegation must not ack an error: %+v", dl.sends)
	}
}

// TestSpentCapStillSpawns: a folder whose gateway spend is over its cap is
// spawned like any other. The gateway refuses the model call itself; routd only
// moves the team onto the operator's cap.
func TestSpentCapStillSpawns(t *testing.T) {
	db, loop, runner, fake := gatewayLoop(t, "demo")
	if err := groups.SetFolderCap(db.Store, "demo", 100); err != nil {
		t.Fatal(err)
	}
	fake.setTeam("demo", 150, 50)

	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatalf("process: %v", err)
	}
	if runner.req.TurnID == "" {
		t.Fatal("spent-cap turn was not spawned; the gateway enforces the cap, routd does not")
	}
	if cap, _ := fake.teamCap("demo"); cap != 100 {
		t.Errorf("gateway team cap = %d cents, want the operator's 100", cap)
	}
}

// TestSpawnsUnderCap: a folder under its cap dispatches normally.
func TestSpawnsUnderCap(t *testing.T) {
	db, loop, runner, fake := gatewayLoop(t, "demo")
	if err := groups.SetFolderCap(db.Store, "demo", 1000); err != nil {
		t.Fatal(err)
	}
	fake.setTeam("demo", 150, 1000)

	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatalf("process: %v", err)
	}
	if runner.req.TurnID == "" {
		t.Fatal("under-cap turn dispatched no run")
	}
}

// TestSpawnsZeroCapUncapped: a folder with cap=0 (the default) is uncapped
// regardless of what the gateway metered — the turn dispatches.
func TestSpawnsZeroCapUncapped(t *testing.T) {
	_, loop, runner, fake := gatewayLoop(t, "demo") // cap defaults to 0
	fake.setTeam("demo", 9999, 0)

	if err := loop.processAndReplay("web:demo"); err != nil {
		t.Fatalf("process: %v", err)
	}
	if runner.req.TurnID == "" {
		t.Fatal("zero-cap folder was gated")
	}
}

func TestStopCancelsQueuedInput(t *testing.T) {
	for _, tc := range []struct {
		name     string
		contents []string
		wantRuns []string
		wantStop bool
	}{
		{"a question then the cancel", []string{"do X", "/stop"}, nil, true},
		{"the cancel then a question", []string{"/stop", "do Y"}, []string{"do Y"}, false},
		{"a question either side", []string{"do X", "/stop", "do Y"}, []string{"do Y"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := memDB(t)
			sr := &stopRunner{resp: runedv1.StopRunResponse{Killed: true}}
			loop := NewLoop(db, sr, LoopConfig{})
			loop.StopQueue()
			loop.channels = &recChannel{}
			if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
				t.Fatal(err)
			}
			doSetRoutes(t, db, []core.Route{{Seq: 0, Match: "chat_jid=tg:1", Target: "demo"}})

			base := time.Now().UTC().Add(-time.Minute)
			for i, content := range tc.contents {
				if err := db.PutMessage(core.Message{
					ID: fmt.Sprintf("m%d", i), ChatJID: "tg:1", Sender: "u",
					Content: content, Timestamp: base.Add(time.Duration(i) * time.Second),
					Verb: "message",
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := loop.processGroupMessages("tg:1"); err != nil {
				t.Fatalf("process: %v", err)
			}

			if stopped := sr.folder == "demo"; stopped != tc.wantStop {
				t.Errorf("runed asked to stop folder %q, want a stop request: %v", sr.folder, tc.wantStop)
			}
			if err := loop.processGroupMessages("tg:1"); err != nil {
				t.Fatal(err)
			}
			// The batch is the RENDERED prompt, so the question is which
			// contents reached a turn at all.
			var got []string
			for _, want := range []string{"do X", "do Y"} {
				for _, run := range sr.runs {
					if strings.Contains(run.batch, want) {
						got = append(got, want)
						break
					}
				}
			}
			if !slices.Equal(got, tc.wantRuns) {
				t.Errorf("dispatched %v, want %v (turns=%d)", got, tc.wantRuns, len(sr.runs))
			}
		})
	}
}

func TestSteerBusyKeepsInputAndCommand(t *testing.T) {
	db := memDB(t)
	loop := NewLoop(db, runnerFn(func(context.Context, runedv1.RunRequest) (runedv1.RunOutcome, error) {
		return runedv1.RunOutcome{Busy: true}, nil
	}), LoopConfig{})
	loop.StopQueue()
	loop.channels = &recChannel{}
	if err := groups.PutGroupRow(db.Store, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	doSetRoutes(t, db, []core.Route{{Seq: 0, Match: "chat_jid=tg:1", Target: "demo"}})

	logs := captureInfoLog(t)
	base := time.Now().UTC().Add(-time.Minute)
	for i, m := range []struct{ id, sender, content string }{
		{"q1", "telegram:user/7", "the secret question"},
		{"s1", "telegram:user/7", "/ping"},
	} {
		if m.id == "s1" {
			if err := loop.processGroupMessages("tg:1"); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.PutMessage(core.Message{
			ID: m.id, ChatJID: "tg:1", Sender: m.sender, Content: m.content,
			Timestamp: base.Add(time.Duration(i) * time.Second), Verb: "message",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := loop.processGroupMessages("tg:1"); err != nil {
		t.Fatalf("process: %v", err)
	}

	queued, ok := turns.TurnContextOf(db.Store, "q1")
	if !ok || queued.State != "pending_retry" || queued.RetryCount != 1 {
		t.Fatalf("command did not preserve unlaunched input: %+v", queued)
	}
	if cursor := db.GetAgentCursor("tg:1"); !strings.HasSuffix(cursor, "\x1fs1") {
		t.Fatalf("command cursor=%q", cursor)
	}
	pending, err := messages.NewMessagesForChat(context.Background(), db.Store, "tg:1", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"q1", "s1"} {
		if !slices.ContainsFunc(pending, func(m core.Message) bool { return m.ID == id }) {
			t.Errorf("busy turn lost pending row %s", id)
		}
	}
	out := logs()
	if strings.Contains(out, "not re-fed") {
		t.Errorf("busy turn reported input loss:\n%s", out)
	}
	if strings.Contains(out, "the secret question") {
		t.Errorf("the log copied message content:\n%s", out)
	}
}

// /link gives the sender a page that binds their own chat identity, in a direct
// chat only: in a group another member could open it first.
func TestCmdLink(t *testing.T) {
	db, loop, _ := recLoop(t)
	dl := &recChannel{}
	loop.channels = dl
	loop.webHost = "demo.example"
	_ = groups.PutGroupRow(db.Store, core.Group{Folder: "demo"})
	send := func(jid, sender string) string {
		t.Helper()
		msg := core.Message{ID: core.MsgID("m"), ChatJID: jid, Sender: sender, Content: "/link", Timestamp: time.Now().UTC()}
		if !loop.handleCommand(jid, msg, "demo") {
			t.Fatal("/link not consumed")
		}
		return lastAck(t, dl)
	}

	got := send("telegram:user/42", "telegram:user/42")
	_, token, ok := strings.Cut(got, "https://demo.example/pair/")
	if !ok {
		t.Fatalf("/link ack=%q want a pairing link", got)
	}
	if jid, err := onboarding.RedeemPairing(db.Store, token, "google:alice"); err != nil || jid != "telegram:user/42" {
		t.Fatalf("the link binds %q (%v)", jid, err)
	}

	if err := chats.SetChatIsGroup(db.Store, "telegram:group/7", true); err != nil {
		t.Fatal(err)
	}
	if got := send("telegram:group/7", "telegram:user/42"); strings.Contains(got, "/pair/") {
		t.Errorf("a group got a link: %q", got)
	}
	if got := send("web:demo", "web:guest"); strings.Contains(got, "/pair/") {
		t.Errorf("a web sender got a link: %q", got)
	}
}
