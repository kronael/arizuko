package routd

import (
	"slices"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/store/acl"
)

// buildRoutdFns.RevokeInvite enforces folder ownership: onbod's DELETE is
// ref-only, so the closure first lists the folder's own invites and refuses a
// ref it didn't issue — an agent can't revoke another folder's invite.
func TestBuildRoutdFns_RevokeInvite_OwnershipGate(t *testing.T) {
	db := memDB(t)

	fo := &fakeOnbod{listed: []ipc.InviteInfo{{Ref: "ref-mine", TargetGlob: "demo/", IssuedBySub: "agent:demo"}}}
	loop := NewLoop(db, &recRunner{}, LoopConfig{})
	loop.SetOnbodClient(fo)
	srv := NewServer(db, loop, nil, nil, 0, "")

	fns := srv.buildRoutdFns(turnMCP{folder: "demo"})

	// Owned ref → revoked.
	if err := fns.RevokeInvite("ref-mine"); err != nil {
		t.Fatalf("RevokeInvite(owned): %v", err)
	}
	if len(fo.revoked) != 1 || fo.revoked[0] != "ref-mine" {
		t.Fatalf("revoked = %v, want [ref-mine]", fo.revoked)
	}

	// Ref issued by another folder → rejected before the DELETE.
	err := fns.RevokeInvite("someone-elses")
	if err == nil {
		t.Fatalf("RevokeInvite(cross-folder) should be rejected")
	}
	if len(fo.revoked) != 1 {
		t.Fatalf("cross-folder revoke leaked to onbod: %v", fo.revoked)
	}
}

// CreateInvite + ListInvites federate to onbod and map to ipc.InviteInfo;
// ListInvites scopes to "agent:<folder>" so an agent sees only its own.
func TestBuildRoutdFns_InviteCreateList(t *testing.T) {
	db := memDB(t)

	exp := time.Date(2030, 5, 1, 0, 0, 0, 0, time.UTC)
	fo := &fakeOnbod{listed: []ipc.InviteInfo{{Ref: "ref-t1", TargetGlob: "demo/", MaxUses: 2, ExpiresAt: &exp}}}
	loop := NewLoop(db, &recRunner{}, LoopConfig{})
	loop.SetOnbodClient(fo)
	srv := NewServer(db, loop, nil, nil, 0, "")
	fns := srv.buildRoutdFns(turnMCP{folder: "demo"})

	if err := acl.PutACLRow(db.Store, core.ACLRow{Principal: "folder:demo", Action: "mcp:*", Scope: "demo/**", Effect: "allow"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fns.CreateInvite("demo/sub", "", 1, &exp); err == nil {
		t.Fatal("invite without grant option succeeded")
	}
	if err := acl.PutACLRow(db.Store, core.ACLRow{Principal: "folder:demo", Action: "admin", Scope: "demo/**", Effect: "allow", GrantOption: true}); err != nil {
		t.Fatal(err)
	}
	inv, err := fns.CreateInvite("demo/sub", "", 1, &exp)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if inv.TargetGlob != "demo/sub" || inv.IssuedBySub != "agent:demo" {
		t.Fatalf("CreateInvite mapped wrong: %+v", inv)
	}

	invs, err := fns.ListInvites("agent:demo")
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	if len(invs) != 1 || invs[0].Ref != "ref-t1" || invs[0].ExpiresAt == nil {
		t.Fatalf("ListInvites mapped wrong: %+v", invs)
	}
	// The list face carries no bearer — onbod's list JSON has no token field, so
	// it decodes empty and the agent can never read a live invite back.
	if invs[0].Token != "" {
		t.Fatalf("ListInvites leaked a token: %q", invs[0].Token)
	}
}

// nil onbod (ONBOD_URL unset) → the invite closures return a clear error
// instead of nil-derefing.
func TestBuildRoutdFns_InviteNoOnbod(t *testing.T) {
	db := memDB(t)
	srv := NewServer(db, NewLoop(db, &recRunner{}, LoopConfig{}), nil, nil, 0, "")
	fns := srv.buildRoutdFns(turnMCP{folder: "demo"})

	if _, err := fns.CreateInvite("demo/", "", 1, nil); err == nil {
		t.Fatalf("CreateInvite with nil onbod should error")
	}
	if _, err := fns.ListInvites("agent:demo"); err == nil {
		t.Fatalf("ListInvites with nil onbod should error")
	}
	if err := fns.RevokeInvite("x"); err == nil {
		t.Fatalf("RevokeInvite with nil onbod should error")
	}
}

func TestInviteElevatedUsesSender(t *testing.T) {
	db := memDB(t)
	if err := acl.AddMembership(db.Store, "github:op", "role:operator", "test"); err != nil {
		t.Fatal(err)
	}
	fo := &fakeOnbod{}
	loop := NewLoop(db, &recRunner{}, LoopConfig{})
	loop.SetOnbodClient(fo)
	srv := NewServer(db, loop, nil, nil, 0, "")
	turn := turnMCP{folder: "demo", trigger: "github:op"}
	if _, err := srv.buildRoutdFns(turn).CreateInvite("demo/", "", 1, nil); err == nil {
		t.Fatal("unelevated invite succeeded")
	}
	// A waiting chat belongs to no folder: the full grant on demo reaches none.
	if err := acl.PutACLRow(db.Store, core.ACLRow{Principal: "folder:demo", Action: "admin", Scope: "demo/**", Effect: "allow", GrantOption: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.buildRoutdFns(turn).CreateInvite("demo/", "telegram:user/9", 1, nil); err == nil || len(fo.created) != 0 {
		t.Fatalf("a folder turn invited a waiting chat: err=%v calls=%v", err, fo.created)
	}
	turn.elevated = true
	inv, err := srv.buildRoutdFns(turn).CreateInvite("demo/", "", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if inv.IssuedBySub != "github:op" {
		t.Fatalf("issuer = %q", inv.IssuedBySub)
	}
	sent, err := srv.buildRoutdFns(turn).CreateInvite("demo/", "telegram:user/9", 1, nil)
	if err != nil || sent.AcceptURL == "" || sent.IssuedBySub != "github:op" || !slices.Contains(fo.created, "telegram:user/9 demo/") {
		t.Fatalf("invite to a chat: %+v %v, onbod saw %v", sent, err, fo.created)
	}
}

// An elevated turn mints under the person, so it reads and revokes every invite;
// a folder's own turn keeps to the folder's.
func TestInviteElevatedListsAndRevokesEveryInvite(t *testing.T) {
	db := memDB(t)
	fo := &fakeOnbod{listed: []ipc.InviteInfo{
		{Ref: "by-agent", IssuedBySub: "agent:demo"}, {Ref: "by-person", IssuedBySub: "github:op"},
	}}
	loop := NewLoop(db, &recRunner{}, LoopConfig{})
	loop.SetOnbodClient(fo)
	srv := NewServer(db, loop, nil, nil, 0, "")
	for elevated, want := range map[bool]int{false: 1, true: 2} {
		fo.revoked = nil
		fns := srv.buildRoutdFns(turnMCP{folder: "demo", trigger: "github:op", elevated: elevated})
		if got, err := fns.ListInvites("agent:demo"); err != nil || len(got) != want {
			t.Errorf("elevated=%v lists %+v err=%v, want %d", elevated, got, err, want)
		}
		if err := fns.RevokeInvite("by-person"); (err == nil) != elevated || (len(fo.revoked) == 1) != elevated {
			t.Errorf("elevated=%v revoke err=%v revoked=%v", elevated, err, fo.revoked)
		}
	}
}
