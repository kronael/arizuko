package invites

// invite_redemptions_test.go proves the two properties the create-world path
// rests on: the redemption a caller reads is their MOST RECENT one, and spending
// it is a claim that exactly one caller wins.

import (
	"context"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"testing"
)

// seedRedemption records one redemption through the writer the invite path uses.
func seedRedemption(t *testing.T, s *store.Store, userSub, glob string) {
	t.Helper()
	at, err := redemptionNowStamp()
	if err != nil {
		t.Fatal(err)
	}
	w, err := RedemptionWrite(userSub, at, glob, "", "")
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := s.TryWriteEntities(context.Background(), nil, w)
	if err != nil || !recorded {
		t.Fatalf("seed a redemption for %s: recorded=%v err=%v", userSub, recorded, err)
	}
}

// A caller holding two redemptions is answering the invite they just followed,
// so the read answers the most recent — and the position is what orders them,
// which is why the instant is the identity.
func TestARedemptionReadAnswersTheMostRecentOne(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	seedRedemption(t, s, "github:bob", "first/")
	seedRedemption(t, s, "github:bob", "second/")
	seedRedemption(t, s, "github:alice", "other/")

	r, held, err := LatestRedemption(ctx, s, "github:bob")
	if err != nil || !held {
		t.Fatalf("held=%v err=%v", held, err)
	}
	if r.TargetGlob != "second/" {
		t.Fatalf("the read answered %q, want the most recent: a world is created under the "+
			"parent this names", r.TargetGlob)
	}
	// The person is the PARTITION, so nobody else's redemption is reachable.
	other, held, err := LatestRedemption(ctx, s, "github:alice")
	if err != nil || !held || other.TargetGlob != "other/" {
		t.Fatalf("alice read %+v held=%v err=%v", other, held, err)
	}
	if _, held, err := LatestRedemption(ctx, s, "github:nobody"); err != nil || held {
		t.Fatalf("a person with no redemption answered held=%v err=%v", held, err)
	}
}

// Spending is a CLAIM: two create-world posts that derived the same redemption
// cannot both spend it, so one invite redemption is one world. The delete's own
// refusal is the answer, and it is what a resubmitted form meets.
func TestARedemptionIsSpentExactlyOnce(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	seedRedemption(t, s, "github:bob", "acme/")
	r, held, err := LatestRedemption(ctx, s, "github:bob")
	if err != nil || !held {
		t.Fatalf("held=%v err=%v", held, err)
	}

	spent, err := SpendRedemption(ctx, s, "github:bob", r)
	if err != nil || !spent {
		t.Fatalf("the first spend answered %v err=%v", spent, err)
	}
	// The SAME redemption, spent again — a resubmitted form, a second tab.
	spent, err = SpendRedemption(ctx, s, "github:bob", r)
	if err != nil {
		t.Fatal(err)
	}
	if spent {
		t.Fatal("one redemption was spent twice; a replay derives the same parent and " +
			"creates a second world under it")
	}
	if _, held, err := LatestRedemption(ctx, s, "github:bob"); err != nil || held {
		t.Fatalf("a spent redemption is still readable: held=%v err=%v", held, err)
	}
}

// Two redemptions are two worlds: spending one leaves the other, so a caller who
// followed two invites still gets both.
func TestSpendingOneRedemptionLeavesTheOther(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	seedRedemption(t, s, "github:bob", "first/")
	seedRedemption(t, s, "github:bob", "second/")

	r, _, err := LatestRedemption(ctx, s, "github:bob")
	if err != nil {
		t.Fatal(err)
	}
	if spent, err := SpendRedemption(ctx, s, "github:bob", r); err != nil || !spent {
		t.Fatalf("spend=%v err=%v", spent, err)
	}
	next, held, err := LatestRedemption(ctx, s, "github:bob")
	if err != nil || !held {
		t.Fatalf("the second redemption went with the first: held=%v err=%v", held, err)
	}
	if next.TargetGlob != "first/" {
		t.Fatalf("the remaining redemption is %q, want first/", next.TargetGlob)
	}
}

// A caller cannot spend a redemption it never read: the position is unexported,
// so the only Redemption a caller holds is one the read handed it, and the zero
// value names no item.
func TestAZeroRedemptionSpendsNothing(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	seedRedemption(t, s, "github:bob", "acme/")
	if _, err := SpendRedemption(ctx, s, "github:bob", Redemption{}); err == nil {
		t.Fatal("a redemption nobody read was accepted for spending")
	}
	if n := storetest.CountItems(t, s, schema.InviteRedemptions, "github:bob"); n != 1 {
		t.Fatalf("%d redemptions left, want the one that was never spent", n)
	}
}

func TestConsumedSubgroupInviteRecordsIssuer(t *testing.T) {
	s := storetest.OpenMem(t)
	_, token, err := CreateInvite(s, "acme/", "github:issuer", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsumeInviteNoGrant(s, token, "github:bob"); err != nil {
		t.Fatal(err)
	}
	r, held, err := LatestRedemption(context.Background(), s, "github:bob")
	if err != nil || !held || r.IssuedBy != "github:issuer" {
		t.Fatalf("redemption=%+v held=%v err=%v", r, held, err)
	}
}
