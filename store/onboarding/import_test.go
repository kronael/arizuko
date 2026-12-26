package onboarding

// import.go, exercised on the entities alone so the bodies run on BOTH engines
// — a writer that only works on the engine it was written against is the drift
// the conformance suite exists to catch (entities_test.go says why the subject
// is openEntities).

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/invites"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

// The three sets land, and they land where their readers look — read back
// through the very methods onbod calls, so an item written at a coordinate the
// engine does not read would fail here rather than on a live instance.
func TestImportOnbodLandsWhereTheReadersLook(t *testing.T) {
	s := storetest.OpenMem(t)
	snap := OnbodSnapshot{
		Admissions: []OnboardingRow{
			{JID: "telegram:user/1", Status: schema.StatusAwaitingMessage, Created: "2026-01-01T00:00:00Z"},
			{
				JID: "telegram:user/2", Status: schema.StatusQueued, UserSub: "github:alice",
				Gate: "github:org=co", Created: "2026-01-02T00:00:00Z",
				PromptedAt: "2026-01-02T00:01:00Z", QueuedAt: "2026-01-02T00:02:00Z",
			},
		},
		Gates: []OnboardingGate{{Gate: "github:org=co", LimitPerDay: 10, Enabled: true}},
		Invites: []invites.ArchiveInviteRow{{
			Ref: "ref1", TargetGlob: "atlas/**", IssuedBySub: "github:alice",
			IssuedAt: "2026-01-01T00:00:00Z", MaxUses: 3, UsedCount: 1,
		}},
	}
	counts, err := CheckOnbodSnapshot(snap)
	if err != nil {
		t.Fatalf("the rehearsal refused a snapshot the entities can hold: %v", err)
	}
	if counts != (OnbodCounts{Admissions: 2, Gates: 1, Invites: 1}) {
		t.Errorf("rehearsal counted %+v", counts)
	}

	got, err := ImportOnbod(t.Context(), s, snap)
	if err != nil {
		t.Fatalf("ImportOnbod: %v", err)
	}
	if got != counts {
		t.Errorf("import wrote %+v, the rehearsal promised %+v", got, counts)
	}

	rows, err := ListOnboarding(s, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].JID != "telegram:user/2" || rows[0].Gate != "github:org=co" {
		t.Errorf("admissions = %+v", rows)
	}
	// The optional attributes an admission never reached stay ABSENT, so the
	// re-greet poll still sees the first row as never greeted.
	if rows[1].PromptedAt != "" || rows[1].UserSub != "" {
		t.Errorf("a pending admission came back with a verdict: %+v", rows[1])
	}
	gates, err := EnabledGates(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(gates) != 1 || gates[0].LimitPerDay != 10 {
		t.Errorf("gates = %+v", gates)
	}
	invs, err := invites.ListInvites(s, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(invs) != 1 || invs[0].Ref != "ref1" || invs[0].MaxUses != 3 || invs[0].UsedCount != 1 {
		t.Errorf("invites = %+v", invs)
	}

	// Re-runnable: the same source writes the same items, so a retry after a
	// partial run is a retry and not a failure.
	if _, err := ImportOnbod(t.Context(), s, snap); err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if n, _ := CountOnboarding(t.Context(), s); n != 2 {
		t.Errorf("re-import duplicated admissions: %d", n)
	}
}

// The rehearsal names every row it cannot address AT ONCE, because an operator
// deciding what to do about the data needs the whole picture. Three shapes are
// refused: a row with no coordinate, two rows at one coordinate, and an instant
// of the wrong width — the last is the driver's own rule, and a value that
// sorted into the wrong place would fail silently instead (BUGS L97).
func TestCheckOnbodSnapshotNamesEveryUnaddressableRow(t *testing.T) {
	_, err := CheckOnbodSnapshot(OnbodSnapshot{
		Admissions: []OnboardingRow{
			{JID: "", Status: schema.StatusAwaitingMessage, Created: "2026-01-01T00:00:00Z"},
			{JID: "telegram:1", Status: schema.StatusAwaitingMessage, Created: "2026-01-01T00:00:00Z"},
			{JID: "telegram:1", Status: schema.StatusQueued, Created: "2026-01-01T00:00:00Z"},
			{JID: "telegram:2", Status: schema.StatusAwaitingMessage, Created: "2026-01-01"},
		},
		Gates:   []OnboardingGate{{Gate: "", LimitPerDay: 1}},
		Invites: []invites.ArchiveInviteRow{{Ref: "", TargetGlob: "atlas"}},
	})
	if err == nil {
		t.Fatal("the rehearsal accepted four rows the entities cannot address")
	}
	for _, want := range []string{
		"onboarding row carries no jid",
		"two onboarding rows carry telegram:1",
		"declared ordered width is 20",
		"gate row carries no gate",
		"invite carries no ref",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q:\n%v", want, err)
		}
	}
}

// A run that reports zero of an entity is the shape of a fixture pointed at the
// wrong database, and it is ALSO the correct answer for gates on every live
// instance. Nothing here can tell the two apart, which is why the count is
// reported rather than checked.
func TestImportOnbodAcceptsAnEmptySet(t *testing.T) {
	s := storetest.OpenMem(t)
	counts, err := ImportOnbod(t.Context(), s, OnbodSnapshot{})
	if err != nil {
		t.Fatalf("ImportOnbod on an empty snapshot: %v", err)
	}
	if counts != (OnbodCounts{}) {
		t.Errorf("counts = %+v, want every entity at zero", counts)
	}
}

// OnbodSnapshot is the legacy `onboarding`, `onboarding_gates` and `invites`
// tables as the source reads them, as this package's own plain values.
type OnbodSnapshot struct {
	Admissions  []OnboardingRow
	Gates       []OnboardingGate
	Invites     []invites.ArchiveInviteRow
	Redemptions []RedemptionRow
}

// RedemptionRow is one legacy `invite_redemptions` row, carrying the rowid its
// position's suffix is built from.
type RedemptionRow struct {
	RowID      int64
	UserSub    string
	TargetGlob string
	RedeemedAt string
}

// OnbodCounts is what an import wrote, per entity, for the operator to check
// against the source. A ZERO IS NOT AN ALL-CLEAR: `onboarding_gates` is empty
// on all three live instances (2026-09-07), so no gates is correct there and
// the FIRST symptom of a fixture pointed at the wrong database anywhere else.
type OnbodCounts struct {
	Admissions  int
	Gates       int
	Invites     int
	Redemptions int
}

// CheckOnbodSnapshot reports whether the entities can represent snap, writing
// nothing: a row the store cannot address is named before the run that would
// stop half way through.
func CheckOnbodSnapshot(snap OnbodSnapshot) (OnbodCounts, error) {
	_, counts, err := onbodWrites(snap)
	return counts, err
}

// ImportOnbod writes snap into the entities and answers what landed. The
// writes are UNCONDITIONAL, for Import's reason. ImportOnboarding and
// ImportInvites, the archive lane, deliberately do NOT overwrite: a jid the
// target already holds is a live admission a restore must not walk backwards.
func ImportOnbod(ctx context.Context, s *store.Store, snap OnbodSnapshot) (OnbodCounts, error) {
	writes, counts, err := onbodWrites(snap)
	if err != nil {
		return OnbodCounts{}, err
	}
	if _, err := s.ApplyInChunks(ctx, "import onbod's tables", writes); err != nil {
		return OnbodCounts{}, err
	}
	return counts, nil
}

// onbodWrites turns a snapshot into the writes that represent it, or names why
// it cannot be represented. Every refusal is collected and reported at once.
func onbodWrites(snap OnbodSnapshot) ([]objstore.Write, OnbodCounts, error) {
	var (
		writes  []objstore.Write
		counts  OnbodCounts
		refused []string
	)
	// One claimed-coordinate set per entity: the three share a partition.
	claimed := map[string]map[string]bool{
		schema.Onboarding: {}, schema.OnboardingGates: {}, schema.Invites: {}, schema.InviteRedemptions: {},
	}
	take := func(entity, sort, what string) bool {
		if claimed[entity][sort] {
			refused = append(refused, fmt.Sprintf("two %s rows carry %s", what, sort))
			return false
		}
		claimed[entity][sort] = true
		return true
	}
	add := func(w objstore.Write, err error) bool {
		if err != nil {
			refused = append(refused, err.Error())
			return false
		}
		// The width rule is the DRIVER's, so it is checked with the driver's
		// own validator rather than a second copy of the widths (BUGS L97).
		if err := objstore.ValidateBatch(nil, []objstore.Write{w}); err != nil {
			refused = append(refused, err.Error())
			return false
		}
		writes = append(writes, w)
		return true
	}
	for _, r := range snap.Admissions {
		if r.JID != "" && !take(schema.Onboarding, r.JID, "onboarding") {
			continue
		}
		if add(onboardingPut(r)) {
			counts.Admissions++
		}
	}
	for _, g := range snap.Gates {
		if g.Gate != "" && !take(schema.OnboardingGates, g.Gate, "gate") {
			continue
		}
		if add(gatePut(g)) {
			counts.Gates++
		}
	}
	for _, inv := range snap.Invites {
		if inv.Ref != "" && !take(schema.Invites, inv.Ref, "invite") {
			continue
		}
		if add(invites.ArchiveInvitePut(inv)) {
			counts.Invites++
		}
	}
	for _, r := range snap.Redemptions {
		w, err := redemptionRowPut(r)
		if err != nil {
			refused = append(refused, err.Error())
			continue
		}
		// The person is the PARTITION, so only a repeat inside one partition
		// is a collision.
		if !take(schema.InviteRedemptions, w.Key.Partition+schema.KeySep+w.Key.Sort, "redemption") {
			continue
		}
		if add(w, nil) {
			counts.Redemptions++
		}
	}
	if len(refused) > 0 {
		return nil, OnbodCounts{}, fmt.Errorf("%d rows the entities cannot address:\n  %s",
			len(refused), strings.Join(refused, "\n  "))
	}
	return writes, counts, nil
}

// normaliseInstant re-renders one stored instant at core.TS's width; a value
// none of the layouts reads is an error.
func normaliseInstant(entity, attr, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	for _, layout := range schema.InstantLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return core.TS(t), nil
		}
	}
	return "", fmt.Errorf("%s.%s is %q, which is not an instant this reads", entity, attr, raw)
}

// redemptionRowPut renders one legacy row as the item it becomes. `redeemed_at`
// is second-precision, so the row number is what keeps two redemptions of one
// second in order.
func redemptionRowPut(r RedemptionRow) (objstore.Write, error) {
	at, err := normaliseInstant(schema.InviteRedemptions, "redeemed_at", r.RedeemedAt)
	if err != nil {
		return objstore.Write{}, err
	}
	if r.RowID < 0 {
		return objstore.Write{}, fmt.Errorf("invite redemption id %d is not a row number, "+
			"and it is what keeps two redemptions of one second apart", r.RowID)
	}
	return invites.RedemptionWrite(r.UserSub, invites.RedemptionStamp(at, fmt.Sprintf("%08x", r.RowID)), r.TargetGlob, "", "")

}

// gatePut renders a whole gate as the item that stores it, for the migration
// tool; the live writers move one attribute at a time.
func gatePut(g OnboardingGate) (objstore.Write, error) {
	key, err := gateKey(g.Gate)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Put, Entity: schema.OnboardingGates, Key: key,
		Attrs: map[string]string{
			schema.AttrGateLimitPerDay: strconv.Itoa(g.LimitPerDay),
			schema.AttrGateEnabled:     strconv.Itoa(store.Btoi(g.Enabled)),
		},
	}, nil
}

// The move that carries a legacy row builds the position out of the instant it
// was redeemed at and the row number that broke a tie, so two redemptions of one
// second keep the order the read answered them in.
func TestTheCarriedRedemptionsKeepTheirOrder(t *testing.T) {
	s := storetest.OpenMem(t)
	ctx := context.Background()
	if _, err := ImportOnbod(ctx, s, OnbodSnapshot{Redemptions: []RedemptionRow{
		{RowID: 1, UserSub: "github:bob", TargetGlob: "first/",
			RedeemedAt: "2026-08-07T00:00:00Z"},
		{RowID: 2, UserSub: "github:bob", TargetGlob: "second/",
			RedeemedAt: "2026-08-07T00:00:00Z"},
	}}); err != nil {
		t.Fatalf("carry the redemptions: %v", err)
	}
	r, held, err := invites.LatestRedemption(ctx, s, "github:bob")
	if err != nil || !held {
		t.Fatalf("held=%v err=%v", held, err)
	}
	if r.TargetGlob != "second/" {
		t.Fatalf("the most recent carried redemption is %q, want second/: two rows of one "+
			"second lost the order their ids gave them", r.TargetGlob)
	}
}
