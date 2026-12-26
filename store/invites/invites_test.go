package invites

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/conformance"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestInviteCRUD(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	inv, token, err := CreateInvite(s, "alice/", "github:alice", 3, nil)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if len(token) != 64 {
		t.Errorf("token len = %d, want 64", len(token))
	}
	if inv.Ref != schema.TokenRef(token) {
		t.Errorf("Ref = %q, want TokenRef(token)", inv.Ref)
	}
	if inv.TargetGlob != "alice/" || inv.IssuedBySub != "github:alice" || inv.MaxUses != 3 || inv.UsedCount != 0 {
		t.Errorf("CreateInvite returned wrong values: %+v", inv)
	}
	if inv.IssuedAt.IsZero() {
		t.Error("IssuedAt should be set")
	}

	got, err := GetInvite(s, token)
	if err != nil {
		t.Fatalf("GetInvite: %v", err)
	}
	if got.TargetGlob != "alice/" || got.IssuedBySub != "github:alice" {
		t.Errorf("GetInvite mismatch: %+v", got)
	}

	if _, _, err := CreateInvite(s, "bob", "github:alice", 1, nil); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if _, _, err := CreateInvite(s, "eve", "github:eve", 1, nil); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	all, err := ListInvites(s, "")
	if err != nil {
		t.Fatalf("ListInvites: %v", err)
	}
	if len(all) != 3 {
		t.Errorf("want 3 invites, got %d", len(all))
	}

	mine, err := ListInvites(s, "github:alice")
	if err != nil {
		t.Fatalf("ListInvites(alice): %v", err)
	}
	if len(mine) != 2 {
		t.Errorf("want 2 invites for alice, got %d", len(mine))
	}

	if err := RevokeInviteByRef(s, inv.Ref); err != nil {
		t.Fatalf("RevokeInvite: %v", err)
	}
	if _, err := GetInvite(s, token); err == nil {
		t.Error("expected GetInvite to fail after revoke")
	}
}

// A revoke names whoever the store acts for; a store that acts for nobody
// records "system".
func TestRevokeInviteAuditNamesTheCaller(t *testing.T) {
	s := storetest.OpenMem(t)
	byUser, _, err := CreateInvite(s, "alice", "github:alice", 1, nil)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	bySystem, _, err := CreateInvite(s, "bob", "github:alice", 1, nil)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if err := RevokeInviteByRef(s.AsUser("github:op"), byUser.Ref); err != nil {
		t.Fatalf("revoke as user: %v", err)
	}
	if err := RevokeInviteByRef(s, bySystem.Ref); err != nil {
		t.Fatalf("revoke as system: %v", err)
	}
	rows, err := audit.Query(context.Background(), s.Obj(), audit.Filter{Limit: audit.MaxLimit})
	if err != nil {
		t.Fatalf("audit.Query: %v", err)
	}
	actors := map[string]audit.Row{}
	for _, r := range rows {
		if r.Action == "invite.revoke" {
			actors[r.Resource] = r
		}
	}
	user, system := actors["invites/"+byUser.Ref[:8]], actors["invites/"+bySystem.Ref[:8]]
	if user.Actor != "user:github:op" || user.ActorSub != "github:op" || user.Surface != audit.SurfaceREST {
		t.Errorf("revoke as user audited %+v, want user:github:op over rest", user)
	}
	if system.Actor != "system" || system.ActorSub != "" || system.Surface != audit.SurfaceGateway {
		t.Errorf("revoke as system audited %+v, want system over gateway", system)
	}
}

func TestInviteCreateExpiresAt(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	exp := time.Now().Add(24 * time.Hour)
	_, token, err := CreateInvite(s, "alice", "github:alice", 1, &exp)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	got, err := GetInvite(s, token)
	if err != nil {
		t.Fatalf("GetInvite: %v", err)
	}
	if got.ExpiresAt == nil {
		t.Fatal("ExpiresAt should be set")
	}
	if !got.ExpiresAt.Equal(exp.UTC().Truncate(time.Second)) {
		// RFC3339 truncates sub-second precision; truncate exp the same way for comparison.
		want := exp.UTC().Truncate(time.Second)
		if !got.ExpiresAt.Equal(want) {
			t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, want)
		}
	}
}

// ConsumeInviteNoGrant increments used_count and audits without writing an ACL grant.
func TestConsumeInviteNoGrantSkipsACL(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	_, token, _ := CreateInvite(s, "alice", "github:alice", 2, nil)
	got, err := ConsumeInviteNoGrant(s, token, "github:bob")
	if err != nil {
		t.Fatalf("ConsumeInviteNoGrant: %v", err)
	}
	if got.UsedCount != 1 {
		t.Errorf("used_count = %d, want 1", got.UsedCount)
	}

	// No acl row written by the no-grant path.
	rows, err := acl.ListACL(s, "github:bob")
	if err != nil {
		t.Fatalf("ListACL: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("the no-grant path wrote an acl row: %+v", rows)
	}
}

func TestConsumeInviteExhausted(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	_, token, _ := CreateInvite(s, "alice", "github:alice", 1, nil)
	if _, err := ConsumeInviteNoGrant(s, token, "github:bob"); err != nil {
		t.Fatalf("first consume: %v", err)
	}
	_, err := ConsumeInviteNoGrant(s, token, "github:eve")
	if !errors.Is(err, ErrInviteUnavailable) {
		t.Errorf("second consume: want ErrInviteUnavailable, got %v", err)
	}
}

func TestConsumeInviteExpired(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	past := time.Now().Add(-time.Hour)
	_, token, _ := CreateInvite(s, "alice", "github:alice", 1, &past)
	_, err := ConsumeInviteNoGrant(s, token, "github:bob")
	if !errors.Is(err, ErrInviteUnavailable) {
		t.Errorf("expired consume: want ErrInviteUnavailable, got %v", err)
	}
}

func TestConsumeInviteUnknownToken(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	_, err := ConsumeInviteNoGrant(s, "doesnotexist", "github:bob")
	if !errors.Is(err, ErrInviteUnavailable) {
		t.Errorf("unknown token: want ErrInviteUnavailable, got %v", err)
	}
}

// ConsumeInvite must be atomic across concurrent goroutines: exactly
// max_uses succeed even with simulated parallel redemptions.
func TestConsumeInviteAtomicConcurrent(t *testing.T) {
	s := storetest.OpenMem(t)

	const maxUses = 5
	const racers = 20
	_, token, _ := CreateInvite(s, "alice", "github:alice", maxUses, nil)

	var (
		wg      sync.WaitGroup
		succeed int64
	)
	start := make(chan struct{})
	for i := range racers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			user := "user-" + string(rune('A'+i))
			// A redemption that LOSES the race reports ErrInviteUnavailable
			// rather than an error, so anything else here is a real fault.
			_, err := ConsumeInviteNoGrant(s, token, user)
			if err != nil && !errors.Is(err, ErrInviteUnavailable) {
				t.Errorf("ConsumeInvite: %v", err)
			}
			if err == nil {
				atomic.AddInt64(&succeed, 1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	// Hard invariant: never more than max_uses succeed.
	if succeed > int64(maxUses) {
		t.Errorf("succeed = %d, exceeds max_uses %d", succeed, maxUses)
	}

	// The recorded count must agree with the success count: no lost or extra
	// increments.
	got, _ := GetInvite(s, token)
	if int64(got.UsedCount) != succeed {
		t.Errorf("used_count = %d, succeed = %d", got.UsedCount, succeed)
	}
}

// TestRestoreInviteRollsBackConsume: a single-use invite consumed (used_count→max)
// then RestoreInvite'd (decremented) is redeemable AGAIN — the split's rollback
// when the cross-DB acl grant fails, so an invite is never burned without a grant.
func TestRestoreInviteRollsBackConsume(t *testing.T) {
	s := storetest.OpenMem(t)
	_, token, err := CreateInvite(s, "acme", "github:alice", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsumeInviteNoGrant(s, token, "github:bob"); err != nil {
		t.Fatalf("first consume: %v", err)
	}
	// Exhausted now — a second consume must fail.
	if _, err := ConsumeInviteNoGrant(s, token, "github:carol"); err == nil {
		t.Fatal("expected exhausted invite to reject the second consume")
	}
	// Roll back the first consume (simulating a failed downstream grant).
	if err := RestoreInvite(s, token); err != nil {
		t.Fatalf("RestoreInvite: %v", err)
	}
	// Redeemable again — not burned without a grant.
	if _, err := ConsumeInviteNoGrant(s, token, "github:bob"); err != nil {
		t.Fatalf("consume after restore should succeed: %v", err)
	}
}

// The redemption's COMPARE-AND-SWAP is what makes two concurrent redeemers
// share one use instead of both taking it, and this pins the LOSING side
// deterministically where TestConsumeInviteAtomicConcurrent pins it under
// contention. The condition is the counter value the loser's own read saw; a
// write built from it after somebody else moved the counter is REFUSED, which
// is the answer consumeInvite turns into ErrInviteUnavailable.
func TestUsedCountWriteRefusesAStaleCounter(t *testing.T) {
	s := storetest.OpenMem(t)

	_, token, err := CreateInvite(s, "alice", "github:alice", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The value a redeemer read one round trip ago.
	stale, err := GetInvite(s, token)
	if err != nil {
		t.Fatal(err)
	}
	// Somebody else redeems in the gap.
	if _, err := ConsumeInviteNoGrant(s, token, "github:bob"); err != nil {
		t.Fatalf("the competing redemption: %v", err)
	}
	key, err := inviteKey(stale.Ref)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := s.Obj().GuardedBatch(context.Background(), nil,
		[]objstore.Write{usedCountWrite(key, stale.UsedCount, stale.UsedCount+1)})
	if err != nil {
		t.Fatal(err)
	}
	if committed {
		t.Error("a write built from a counter value that has since moved was committed; " +
			"two redeemers would take one use and the invite would over-issue")
	}
	after, err := GetInvite(s, token)
	if err != nil {
		t.Fatal(err)
	}
	if after.UsedCount != 1 {
		t.Errorf("used_count = %d after one redemption and one refused write, want 1",
			after.UsedCount)
	}
}

// issued_at and expires_at are DECLARED 20 bytes wide: the list orders by one
// and the redemption compares the other, and both are byte comparisons (BUGS
// L97).
func TestInviteInstantsRefuseAnotherWidth(t *testing.T) {
	s := storetest.OpenMem(t)

	_, token, err := CreateInvite(s, "alice", "github:alice", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := inviteKey(schema.TokenRef(token))
	if err != nil {
		t.Fatal(err)
	}
	for _, attr := range []string{schema.AttrInvIssuedAt, schema.AttrInvExpiresAt} {
		_, err := s.Obj().GuardedBatch(context.Background(), nil, []objstore.Write{{
			Op: objstore.Update, Entity: schema.Invites, Key: key,
			Attrs: map[string]string{attr: "2026-01-01"},
		}})
		if err == nil {
			t.Errorf("%s accepted a 10-byte value", attr)
			continue
		}
		if !strings.Contains(err.Error(), "declared ordered width is 20") {
			t.Errorf("%s refused with %v, want the ordered-width reason", attr, err)
		}
	}
}

// TestAConsistentReadSeesAnInviteMintedUnderIt is the regression itself.
//
// objstore.ReadConsistent reads a scope's marker, runs the caller's queries, and
// reads the marker again; it detects EXACTLY the writers that moved the marker
// in their own batch. resreg.ExportSnapshot reads onbod's three resources
// through it, so a mint that commits between the two marker reads is either
// seen on a second attempt or silently missing from an export that then calls
// itself consistent.
//
// The interleave is FORCED rather than raced: conformance.SlipAt fires the mint
// after the read's own query returns, which is the one window the protocol
// compare-and-swaps across. Two concurrency tests in this project stayed green
// against deliberately broken code because that collision usually does not land
// by itself.
func TestAConsistentReadSeesAnInviteMintedUnderIt(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	if _, _, err := CreateInvite(s, "alpha", "operator", 1, nil); err != nil {
		t.Fatalf("mint the invite the export starts from: %v", err)
	}

	var mintErr error
	slipped := conformance.SlipAt(s.Obj(), schema.Invites, 1, func() {
		_, _, mintErr = CreateInvite(s, "beta", "operator", 1, nil)
	})
	seen := -1
	if _, err := objstore.ReadConsistent(ctx, slipped, schema.OwnerScope(schema.OwnerOnbod),
		func(ctx context.Context) error {
			// A retry re-runs this, so what it accumulates it discards first.
			items, err := slipped.Query(ctx, objstore.Query{Entity: schema.Invites, Partition: schema.OwnerOnbod})
			if err != nil {
				return err
			}
			seen = len(items)
			return nil
		}); err != nil {
		t.Fatalf("the consistent read failed: %v", err)
	}
	if mintErr != nil {
		t.Fatalf("mint an invite under the read: %v", mintErr)
	}
	if seen != 2 {
		t.Errorf("the consistent read reported %d invites, want 2: a mint committed between "+
			"the two marker reads, the marker did not move, and an export over this scope "+
			"reports itself consistent over a state no writer ever saw (BUGS L264)", seen)
	}
}

func TestConsumeInviteRecordsRedeemers(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	_, token, err := CreateInvite(s, "alice", "cli", 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"github:bob", "github:carol", "github:bob"} {
		if _, err := ConsumeInviteNoGrant(s, token, sub); err != nil {
			t.Fatal(err)
		}
	}
	got, err := GetInvite(s, token)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"github:bob", "github:carol"}; !slices.Equal(got.Redeemers, want) {
		t.Errorf("redeemers = %v, want %v", got.Redeemers, want)
	}
	rows, err := ExportInvites(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !slices.Equal(rows[0].Redeemers, got.Redeemers) {
		t.Errorf("export lost the redeemers: %+v", rows)
	}
}

// A restored chat invite that lost its chat would be a plain bearer link.
func TestImportInvitesKeepsTheChatBinding(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	row := ArchiveInviteRow{Ref: schema.TokenRef("tok"), TargetGlob: "/", IssuedBySub: "cli",
		IssuedAt: "2026-01-01T00:00:00Z", MaxUses: 1,
		ChatJID: "telegram:user/42", Sender: "telegram:42"}
	if _, err := ImportInvites(t.Context(), s, []ArchiveInviteRow{row}); err != nil {
		t.Fatal(err)
	}
	got, err := GetInvite(s, "tok")
	if err != nil {
		t.Fatal(err)
	}
	if got.ChatJID != row.ChatJID || got.Sender != row.Sender {
		t.Errorf("binding = (%q, %q), want (%q, %q)", got.ChatJID, got.Sender, row.ChatJID, row.Sender)
	}
}
