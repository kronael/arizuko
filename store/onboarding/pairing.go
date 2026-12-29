package onboarding

// Identity pairing (SECURITY.md): redeeming a kind='pair' route token writes the
// acl_membership edge that makes an anonymous channel identity resolve to a
// verified account. A channel identity holds no grants ever; the edge is the
// only bridge, and the only way to write one is for the account owner to
// authenticate and consent.
//
// A pairing credential IS a route token, written through route_tokens.go's own
// helpers: a second spelling would mint credentials at a coordinate
// LookupRouteToken's kind check never reaches. `kind` keeps the two apart, so
// neither credential can be redeemed as the other. The token and the edge
// commit in ONE guarded batch, the cycle walk's marker compare-and-swap
// included (membership.go AddEdgeWith).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// PairingTTL bounds redemption, measured from the token's created_at. Short,
// but it is not the defence: a minter can mint again on demand. Consent at the
// browser step is (SECURITY.md is the security boundary).
const PairingTTL = 10 * time.Minute

// ErrPairingUnavailable is the ONE error for a missing, expired, consumed or
// malformed pairing token. Callers must not let a redeemer tell those apart.
var ErrPairingUnavailable = errors.New("pairing: link unavailable")

// ErrPairingConflict: the channel identity already has a different non-role
// parent. The only distinct error, because it is the only one the user can act
// on; expandPrincipals unions, so a second parent would silently hand the
// identity the union of two humans' authority.
var ErrPairingConflict = errors.New("pairing: channel identity is linked to another account")

// IssuePairingLink mints a pairing token for jid and returns the raw token
// ONCE; only sha256(raw) is stored.
//
// ownerFolder is the CALLER's: routd binds it to the folder the JID already
// routes to, onbod passes "" because a greeting is sent before any human is
// known. Empty writes NO owner_folder attribute, and nothing reads it.
func IssuePairingLink(ctx context.Context, s *store.Store, jid, ownerFolder string) (string, error) {
	raw, w, err := pairingMint(jid, ownerFolder)
	if err != nil {
		return "", err
	}
	if err := s.WriteEntities(ctx, nil, w); err != nil {
		return "", fmt.Errorf("pairing: mint token for %s: %w", jid, err)
	}
	return raw, nil
}

// IssuePairingLinkInto mints a pairing token and buffers its write on the
// caller's set: routd's issue_pairing_link, whose token lands in the batch
// that carries that call's audit row.
func IssuePairingLinkInto(s *store.Store, ws *store.WriteSet, jid, ownerFolder string) (string, error) {
	raw, w, err := pairingMint(jid, ownerFolder)
	if err != nil {
		return "", err
	}
	ws.Add(w)
	return raw, nil
}

// pairingMint generates the bearer and renders the write that stores it: the
// single pairing minter for the agent path and the greeting path. The RAW
// token is answered before anything is written and never read back.
func pairingMint(jid, ownerFolder string) (string, objstore.Write, error) {
	if jid == "" {
		return "", objstore.Write{}, fmt.Errorf("pairing: jid required")
	}
	raw := core.GenHexToken()
	w, err := routes.RouteTokenPut(raw, routes.RouteToken{JID: jid, OwnerFolder: ownerFolder}, schema.RouteTokenKindPair)
	if err != nil {
		return "", objstore.Write{}, fmt.Errorf("pairing: mint token for %s: %w", jid, err)
	}
	return raw, w, nil
}

// SweepExpiredPairings deletes the pairing tokens nobody can redeem any more.
func SweepExpiredPairings(ctx context.Context, s *store.Store) (int, error) {
	return routes.SweepRouteTokens(ctx, s, schema.RouteTokenKindPair, time.Now().Add(-PairingTTL))
}

// PeekPairing resolves a live pairing token to the channel JID it binds WITHOUT
// consuming it. GET on the pairing URL must be side-effect-free: chat platforms
// unfurl links, and an unfurl bot must not spend a pairing.
func PeekPairing(s *store.Store, rawToken string) (string, error) {
	_, jid, err := pairingItem(context.Background(), s, rawToken)
	return jid, err
}

// pairingItem resolves a raw token to its item and the JID it binds,
// kind-scoped to 'pair' and bounded by PairingTTL. An exact key read.
func pairingItem(ctx context.Context, s *store.Store, rawToken string) (objstore.Item, string, error) {
	if rawToken == "" {
		return objstore.Item{}, "", ErrPairingUnavailable
	}
	it, ok, err := routes.RouteTokenItem(ctx, s.Obj(), rawToken, schema.RouteTokenKindPair)
	if err != nil {
		return objstore.Item{}, "", fmt.Errorf("resolve pairing token: %w", err)
	}
	if !ok {
		return objstore.Item{}, "", ErrPairingUnavailable
	}
	ts, err := time.Parse(core.TSLayout, it.Attrs[routes.AttrTokCreatedAt])
	if err != nil {
		return objstore.Item{}, "", fmt.Errorf("parse pairing created_at %q: %w",
			it.Attrs[routes.AttrTokCreatedAt], err)
	}
	if time.Since(ts) > PairingTTL {
		return objstore.Item{}, "", ErrPairingUnavailable
	}
	return it, it.Attrs[schema.AttrTokJID], nil
}

// RedeemPairing binds the channel identity named by rawToken to parentSub and
// consumes the token, in one batch: resolve + age check, reject a different
// non-role parent, insert the edge, delete the token. Returns the paired JID.
// The new authority is live on the identity's next tool call (auth/README.md
// caching).
//
// The consume is CONDITIONAL on the token still being there, so two redeemers
// racing on one link cannot both win: the loser's whole batch is refused, edge
// included, and it gets the same ErrPairingUnavailable an expired link gets.
func RedeemPairing(s *store.Store, rawToken, parentSub string) (string, error) {
	if parentSub == "" {
		return "", ErrPairingUnavailable
	}
	ctx := context.Background()
	it, jid, err := pairingItem(ctx, s, rawToken)
	if err != nil {
		return "", err
	}

	// THE EDGE AND THE TOKEN GO IN ONE BATCH. The token delete is the only
	// guarded write in it, so a false is the token being spent between the read
	// above and this write (BUGS L256).
	spent, err := pair(ctx, s, jid, parentSub, objstore.Write{
		Op: objstore.Delete, Entity: schema.RouteTokens, Key: it.Key,
		Cond: objstore.Cond{Item: objstore.ItemPresent},
	})
	if err != nil {
		return "", err
	}
	if !spent {
		return "", ErrPairingUnavailable
	}
	return jid, nil
}

// CheckPairing answers ErrPairingConflict when the channel identity already
// belongs to an account other than parentSub.
func CheckPairing(s *store.Store, sender, parentSub string) error {
	// One parent per channel identity. Role parents are excluded: a JID may
	// hold a pairing edge and a role membership at once (4e831f10). The rule
	// is about what pairing may write, so it is enforced here and not by a
	// table constraint.
	parents, err := acl.MembershipParents(s.Obj())(context.Background(), sender)
	if err != nil {
		return fmt.Errorf("read existing parent of %s: %w", sender, err)
	}
	for _, p := range parents {
		if !strings.HasPrefix(p, "role:") && p != parentSub {
			return ErrPairingConflict
		}
	}
	return nil
}

// Pair binds sender to parentSub for a consent given without a pairing token.
func Pair(s *store.Store, sender, parentSub string) error {
	_, err := pair(context.Background(), s, sender, parentSub)
	return err
}

// pair is the one writer of a pairing edge. It commits against the version the
// one-parent check read, so two accounts cannot both take one identity.
func pair(ctx context.Context, s *store.Store, sender, parentSub string, also ...objstore.Write) (bool, error) {
	at, err := objstore.ReadConsistent(ctx, s.Obj(), schema.OwnerScope(schema.OwnerRoutd), func(context.Context) error {
		return CheckPairing(s, sender, parentSub)
	})
	if err != nil {
		return false, err
	}
	ok, err := acl.AddEdgeWith(ctx, s, sender, parentSub, schema.PairingAddedBy, at, also...)
	if err != nil {
		return false, fmt.Errorf("pair %s: %w", sender, err)
	}
	return ok, nil
}

// Unpair removes a pairing in one audited batch, proven against the policy
// version its authorization read. ErrPairingUnavailable: no such pairing.
func Unpair(s *store.Store, child, parent string, at objstore.Version) error {
	ws := &store.WriteSet{}
	ws.Prove(at)
	if err := UnpairInto(s, ws, child, parent, ErrPairingUnavailable); err != nil {
		return err
	}
	_, record := audit.WriteFor(s.AuditEvent(audit.CategoryAuthZ, "membership.remove", "acl_membership/"+child+"/"+parent, ""))
	return s.Apply(context.Background(), ws, record)
}

// UnpairInto buffers the deletion of ONE acl_membership edge on the caller's
// write set, scoped to added_by = PairingAddedBy so it can never reach role
// membership or a manifest-applied row. Takes effect on the identity's next
// tool call (auth/README.md caching). `added_by` is an attribute rather than
// part of the coordinate, so it is the write's CONDITION; refused is the "no
// such edge" that refusal means.
func UnpairInto(s *store.Store, ws *store.WriteSet, child, parent string, refused error) error {
	key, err := acl.MembershipKey(child, parent)
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Delete, Entity: schema.ACLMembership, Key: key,
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: schema.AttrMemAddedBy, Op: objstore.Eq, Value: schema.PairingAddedBy},
		}},
	})
}
