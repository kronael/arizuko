package onboarding

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

// seedPairing mints a pairing token through the one minter and dials its age,
// returning the raw token. `created_at` is the only thing the minter does not
// take, and it is what a TTL test has to move.
func seedPairing(t *testing.T, s *store.Store, jid, ownerFolder string, created time.Time) string {
	t.Helper()
	ctx := context.Background()
	raw, err := IssuePairingLink(ctx, s, jid, ownerFolder)
	if err != nil {
		t.Fatalf("seed pairing token: %v", err)
	}
	key, err := routes.RouteTokenKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Update, Entity: schema.RouteTokens, Key: key,
		Attrs: map[string]string{routes.AttrTokCreatedAt: core.TS(created)},
	}); err != nil {
		t.Fatalf("age the pairing token: %v", err)
	}
	return raw
}

func parentOf(t *testing.T, s *store.Store, child string) []string {
	t.Helper()
	edges, err := acl.ParentEdges(s, child)
	if err != nil {
		t.Fatalf("read parents: %v", err)
	}
	var out []string
	for _, e := range edges {
		out = append(out, e.Parent)
	}
	slices.Sort(out)
	return out
}

// A pairing token is not a delivery credential and a delivery token is not a
// pairing credential — resolution is kind-scoped in both directions.
func TestPairing_KindScopedBothWays(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")

	pair := seedPairing(t, s, "telegram:user/1", "acme", time.Now())
	if _, ok := routes.LookupRouteToken(s, pair); ok {
		t.Error("pairing token resolved as a route token")
	}
	if _, err := RedeemPairing(s, pair, "google:alice"); err != nil {
		t.Fatalf("RedeemPairing: %v", err)
	}

	route := routes.GenRouteToken()
	if err := routes.InsertRouteToken(s, route, routes.RouteToken{JID: "web:acme", OwnerFolder: "acme"}); err != nil {
		t.Fatal(err)
	}
	if _, err := PeekPairing(s, route); !errors.Is(err, ErrPairingUnavailable) {
		t.Errorf("PeekPairing(route token) = %v, want ErrPairingUnavailable", err)
	}
	if _, err := RedeemPairing(s, route, "google:alice"); !errors.Is(err, ErrPairingUnavailable) {
		t.Errorf("RedeemPairing(route token) = %v, want ErrPairingUnavailable", err)
	}
	// The route token survived the failed redemption attempt.
	if _, ok := routes.LookupRouteToken(s, route); !ok {
		t.Error("route token consumed by a pairing redemption")
	}
}

// A pairing row is not listed or revoked through the delivery-token surfaces.
func TestPairing_HiddenFromRouteTokenSurfaces(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")
	pair := seedPairing(t, s, "telegram:user/1", "acme", time.Now())

	if got := routes.ListRouteTokens(s, "acme"); len(got) != 0 {
		t.Errorf("ListRouteTokens leaked pairing rows: %+v", got)
	}
	if hit, err := routes.RevokeRouteToken(s, "telegram:user/1", "acme"); err != nil || hit {
		t.Errorf("RevokeRouteToken(pairing) = (%v, %v), want (false, nil)", hit, err)
	}
	if _, err := PeekPairing(s, pair); err != nil {
		t.Errorf("pairing token was destroyed by a route-token revoke: %v", err)
	}
}

// Peek is side-effect-free: an unfurl bot hitting the URL twice must not spend
// the pairing.
func TestPairing_PeekDoesNotConsume(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")
	raw := seedPairing(t, s, "telegram:user/1", "acme", time.Now())

	for i := range 2 {
		jid, err := PeekPairing(s, raw)
		if err != nil || jid != "telegram:user/1" {
			t.Fatalf("peek %d = (%q, %v)", i, jid, err)
		}
	}
	if _, err := RedeemPairing(s, raw, "google:alice"); err != nil {
		t.Fatalf("redeem after two peeks: %v", err)
	}
	if got := parentOf(t, s, "telegram:user/1"); len(got) != 1 || got[0] != "google:alice" {
		t.Fatalf("parents = %v, want [google:alice]", got)
	}
}

// Redemption is single-use: the token is gone afterwards and reports the same
// "link unavailable" as a token that never existed.
func TestPairing_RedeemConsumes(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")
	raw := seedPairing(t, s, "telegram:user/1", "acme", time.Now())

	if _, err := RedeemPairing(s, raw, "google:alice"); err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if _, err := PeekPairing(s, raw); !errors.Is(err, ErrPairingUnavailable) {
		t.Errorf("peek after redeem = %v, want ErrPairingUnavailable", err)
	}
	if _, err := RedeemPairing(s, routes.GenRouteToken(), "google:alice"); !errors.Is(err, ErrPairingUnavailable) {
		t.Error("an unknown token must report ErrPairingUnavailable too")
	}
}

// An expired token fails with the SAME error as a missing one.
func TestPairing_Expired(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")
	old := seedPairing(t, s, "telegram:user/1", "acme", time.Now().Add(-PairingTTL-time.Second))

	if _, err := PeekPairing(s, old); !errors.Is(err, ErrPairingUnavailable) {
		t.Errorf("peek expired = %v, want ErrPairingUnavailable", err)
	}
	if _, err := RedeemPairing(s, old, "google:alice"); !errors.Is(err, ErrPairingUnavailable) {
		t.Errorf("redeem expired = %v, want ErrPairingUnavailable", err)
	}
	if got := parentOf(t, s, "telegram:user/1"); len(got) != 0 {
		t.Fatalf("expired token wrote an edge: %v", got)
	}
	// Just inside the window still works.
	fresh := seedPairing(t, s, "telegram:user/2", "acme", time.Now().Add(-PairingTTL+time.Minute))
	if _, err := RedeemPairing(s, fresh, "google:alice"); err != nil {
		t.Errorf("redeem inside TTL: %v", err)
	}
}

// One parent per channel identity: a second, different parent is refused; the
// same parent again is an idempotent no-op; a role membership does not block.
func TestPairing_OneParent(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")

	first := seedPairing(t, s, "telegram:user/1", "acme", time.Now())
	if _, err := RedeemPairing(s, first, "google:alice"); err != nil {
		t.Fatalf("first pairing: %v", err)
	}

	second := seedPairing(t, s, "telegram:user/1", "acme", time.Now())
	if _, err := RedeemPairing(s, second, "google:mallory"); !errors.Is(err, ErrPairingConflict) {
		t.Fatalf("second parent = %v, want ErrPairingConflict", err)
	}
	if got := parentOf(t, s, "telegram:user/1"); len(got) != 1 || got[0] != "google:alice" {
		t.Fatalf("parents after refused pairing = %v", got)
	}
	// The refused redemption did not consume its token.
	if _, err := PeekPairing(s, second); err != nil {
		t.Errorf("conflicting redemption consumed the token: %v", err)
	}

	// Re-pairing the SAME parent is a no-op that still succeeds.
	if _, err := RedeemPairing(s, second, "google:alice"); err != nil {
		t.Fatalf("re-pair same parent: %v", err)
	}
	if got := parentOf(t, s, "telegram:user/1"); len(got) != 1 {
		t.Fatalf("re-pair duplicated the edge: %v", got)
	}
}

// A role membership on the same JID does NOT block pairing (4e831f10): the
// one-parent rule excludes role: parents.
func TestPairing_RoleParentDoesNotBlock(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")
	if err := acl.PutMembership(s, "telegram:user/1", "role:member", "seed"); err != nil {
		t.Fatalf("seed role membership: %v", err)
	}

	raw := seedPairing(t, s, "telegram:user/1", "acme", time.Now())
	if _, err := RedeemPairing(s, raw, "google:alice"); err != nil {
		t.Fatalf("pairing blocked by a role membership: %v", err)
	}
	got := parentOf(t, s, "telegram:user/1")
	if len(got) != 2 || got[0] != "google:alice" || got[1] != "role:member" {
		t.Fatalf("parents = %v, want [google:alice role:member]", got)
	}
}

// The edge pairing writes is stamped added_by='pairing' — the scope unpair
// keys on so it can never reach role membership.
func TestPairing_EdgeStampedAddedBy(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	seedFolder(t, s, "acme")
	raw := seedPairing(t, s, "telegram:user/1", "acme", time.Now())
	if _, err := RedeemPairing(s, raw, "google:alice"); err != nil {
		t.Fatal(err)
	}
	edges, err := acl.ParentEdges(s, "telegram:user/1")
	if err != nil {
		t.Fatal(err)
	}
	addedBy := ""
	for _, e := range edges {
		if e.Parent == "google:alice" {
			addedBy = e.AddedBy
		}
	}
	if addedBy != schema.PairingAddedBy {
		t.Errorf("added_by = %q, want %q (edges %+v)", addedBy, schema.PairingAddedBy, edges)
	}
}

// A link past its ten minutes is deleted; a live link and a delivery token of
// any age stay.
func TestSweepExpiredPairings(t *testing.T) {
	s := storetest.OpenMem(t)
	old := seedPairing(t, s, "telegram:user/1", "", time.Now().Add(-2*PairingTTL))
	live := seedPairing(t, s, "telegram:user/2", "", time.Now())
	if err := routes.InsertRouteToken(s, "delivery", routes.RouteToken{JID: "hook:acme/x", OwnerFolder: "acme", TargetFolder: "acme"}); err != nil {
		t.Fatal(err)
	}
	if n, err := SweepExpiredPairings(t.Context(), s); err != nil || n != 1 {
		t.Fatalf("swept %d, %v; want 1", n, err)
	}
	if _, held, err := routes.RouteTokenItem(t.Context(), s.Obj(), old, schema.RouteTokenKindPair); err != nil || held {
		t.Errorf("the expired link is still stored: %v", err)
	}
	if _, err := PeekPairing(s, live); err != nil {
		t.Errorf("the live link is gone: %v", err)
	}
	if _, ok := routes.LookupRouteToken(s, "delivery"); !ok {
		t.Error("a delivery token was swept")
	}
}
