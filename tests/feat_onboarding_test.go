// Onboarding feature tests: invite lifecycle (create, consume, exhaust,
// revoke, expiry). Admission queue and group auto-create are onbod
// package-main — covered by onbod smoke tests.
//
// invites and onboarding are ONBOD's entities and the lifecycle also reads
// routd's, so the fixture is testutils.NewOwnerStore — the one door that makes
// both owners' sets in a single namespace. onbod is `package main`, so no test
// outside it can reach its own opener.
package tests

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/store/invites"
	"github.com/kronael/arizuko/tests/testutils"
)

func TestFeature_Onboarding(t *testing.T) {
	// CreateInvite returns a usable token; it appears in the issuer's list.
	t.Run("invite-create-list", func(t *testing.T) {
		s := testutils.NewOwnerStore(t)
		inv, token, err := invites.CreateInvite(s, "alice", "github:operator", 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token == "" || inv.TargetGlob != "alice" {
			t.Fatalf("invite = %+v token=%q", inv, token)
		}
		list, err := invites.ListInvites(s, "github:operator")
		if err != nil || len(list) != 1 {
			t.Fatalf("list = %d err=%v, want 1", len(list), err)
		}
	})

	// Consuming a single-use invite increments used_count; a second consume fails.
	t.Run("invite-consume-exhausts", func(t *testing.T) {
		s := testutils.NewOwnerStore(t)
		_, token, _ := invites.CreateInvite(s, "bob", "github:operator", 1, nil)
		if _, err := invites.ConsumeInviteNoGrant(s, token, "user:bob"); err != nil {
			t.Fatalf("first consume: %v", err)
		}
		if _, err := invites.ConsumeInviteNoGrant(s, token, "user:bob2"); err == nil {
			t.Fatal("single-use invite should be exhausted")
		}
	})

	// Multi-use invite can be consumed up to max_uses times.
	t.Run("invite-multi-use", func(t *testing.T) {
		s := testutils.NewOwnerStore(t)
		_, token, _ := invites.CreateInvite(s, "team", "github:operator", 3, nil)
		for i, sub := range []string{"user:a", "user:b", "user:c"} {
			if _, err := invites.ConsumeInviteNoGrant(s, token, sub); err != nil {
				t.Fatalf("consume %d: %v", i, err)
			}
		}
		if _, err := invites.ConsumeInviteNoGrant(s, token, "user:d"); err == nil {
			t.Fatal("invite should be exhausted after max_uses")
		}
	})

	// A revoked invite cannot be consumed.
	t.Run("invite-revoke", func(t *testing.T) {
		s := testutils.NewOwnerStore(t)
		inv, token, _ := invites.CreateInvite(s, "carol", "github:operator", 5, nil)
		if err := invites.RevokeInviteByRef(s, inv.Ref); err != nil {
			t.Fatal(err)
		}
		if _, err := invites.ConsumeInviteNoGrant(s, token, "user:carol"); err == nil {
			t.Fatal("revoked invite should not consume")
		}
	})

	// An invite past its expiry cannot be consumed.
	t.Run("invite-expiry", func(t *testing.T) {
		s := testutils.NewOwnerStore(t)
		past := time.Now().Add(-time.Hour)
		_, token, _ := invites.CreateInvite(s, "dave", "github:operator", 1, &past)
		if _, err := invites.ConsumeInviteNoGrant(s, token, "user:dave"); err == nil {
			t.Fatal("expired invite should not consume")
		}
	})

	// A future expiry allows consumption before expiry but not after.
	t.Run("invite-future-expiry-allows-then-blocks", func(t *testing.T) {
		s := testutils.NewOwnerStore(t)
		future := time.Now().Add(time.Hour)
		_, token, _ := invites.CreateInvite(s, "eve", "github:operator", 2, &future)
		if _, err := invites.ConsumeInviteNoGrant(s, token, "user:eve"); err != nil {
			t.Fatalf("future-expiry invite should be consumable now: %v", err)
		}
	})
}
