package chats

// merge_test.go is the store-side half of objstore's Merge conformance body.
// That one proves the DRIVER merges rather than replaces; these prove the four
// call sites ask for the merge they need, so a site that reaches for a Put —
// which looks equivalent and is a whole-item replace — names the attribute it
// erased.

import (
	"context"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"testing"
	"time"
)

// TestSetLastReplyNeverMovesTheEngagedFolder is the reply anchor's Init half.
//
// The folder is written on the row this CREATES and never again: a broadcast
// send into a chat some other folder is engaged with would otherwise move the
// engaged folder to the sender, and that folder's window would be hijacked by a
// message nobody routed to it. Only BumpEngagement moves it, because that is the
// write an engagement decision made.
func TestSetLastReplyNeverMovesTheEngagedFolder(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := SetLastReply(s, "slack:T/C", "", "m-1", "atlas/eng"); err != nil {
		t.Fatalf("record the first anchor: %v", err)
	}
	if err := SetLastReply(s, "slack:T/C", "", "m-2", "other/team"); err != nil {
		t.Fatalf("record the second anchor: %v", err)
	}
	if got := LastReplyID(s, "slack:T/C", ""); got != "m-2" {
		t.Errorf("the anchor is %q, want m-2: it is the merged half and moves every time", got)
	}
	it, ok, err := replyStateItem(context.Background(), s, "slack:T/C", "")
	if err != nil || !ok {
		t.Fatalf("read the reply state back: ok=%v err=%v", ok, err)
	}
	if got := it.Attrs[schema.AttrReplyEngagedFolder]; got != "atlas/eng" {
		t.Errorf("the engaged folder is %q, want atlas/eng: a later sender must not take a "+
			"conversation over by answering into it", got)
	}
	// The engagement decision DOES move it.
	if err := BumpEngagement(s, "slack:T/C", "", "other/team", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("bump the window: %v", err)
	}
	e, live := ReadEngagement(s, "slack:T/C", "")
	if !live || e.Folder != "other/team" {
		t.Errorf("after a bump the window is %+v live=%v, want other/team", e, live)
	}
}

// TestADisengageTakesBothAttributesAwayInOneWrite is the merge that carries
// ONLY a removal — the operator's and the agent's disengage, which ends the
// window and un-claims the folder together.
//
// Both go, and they go by being TAKEN AWAY rather than written empty: absent is
// the only null this model has, so a cleared deadline still present would read
// as a window with an unparseable end, and an empty folder left behind would let
// the previous holder keep a window the operator just released. Five separate
// writes are what BUGS O1 cost the onboarding reset; this is one.
func TestADisengageTakesBothAttributesAwayInOneWrite(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	if err := BumpEngagement(s, "slack:T/C", "", "atlas", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("claim the window: %v", err)
	}
	if _, live := ReadEngagement(s, "slack:T/C", ""); !live {
		t.Fatal("the window is not live after the claim")
	}
	if err := BumpEngagement(s, "slack:T/C", "", "", time.Time{}); err != nil {
		t.Fatalf("disengage: %v", err)
	}
	it, ok, err := replyStateItem(ctx, s, "slack:T/C", "")
	if err != nil || !ok {
		t.Fatalf("the row is gone: ok=%v err=%v", ok, err)
	}
	for _, attr := range []string{schema.AttrReplyEngagedUntil, schema.AttrReplyEngagedFolder} {
		if v, has := it.Attrs[attr]; has {
			t.Errorf("%s is still there as %q after a disengage; absent is the only null",
				attr, v)
		}
	}
	// The same write against a pair with NO row creates one and refuses nothing,
	// which is what lets a disengage run before any reply ever landed.
	if err := BumpEngagement(s, "slack:T/NEW", "", "", time.Time{}); err != nil {
		t.Fatalf("disengage a pair that has no row: %v", err)
	}
}
