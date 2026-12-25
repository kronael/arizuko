package invites

// invites.go holds every read and write of `invites`: one item per live invite,
// minted once and consumed up to max_uses times.
//
// The partition is schema.OwnerOnbod: `invites` is a registered resreg resource
// whose owner subsystem IS this string, so a different spelling would hide
// every invite from `arizuko dump` without any read failing. The sort key is
// `ref`, the hash-at-rest handle a redemption resolves a raw bearer to (I1).
// Its width is deliberately NOT declared: nothing compares refs by order, and
// OrderedSort would be a length check wearing an ordering mechanism's clothes.
// The list and the export read the whole collection (4 invites fleet-wide).
//
// The redemption is a compare-and-swap whose condition is THE VALUE THE READ
// SAW; losing it is ErrInviteUnavailable. The redemption item, the counter and
// the audit row commit in ONE batch, so a redemption cannot exist for an invite
// whose counter did not move.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// Invite is one invite row. It carries no raw-token field: the bearer is
// generated, hashed, and returned exactly once by CreateInvite. Every other
// accessor works from Ref, the hash-at-rest key.
type Invite struct {
	Ref         string
	TargetGlob  string
	IssuedBySub string
	IssuedAt    time.Time
	ExpiresAt   *time.Time
	MaxUses     int
	UsedCount   int
	Redeemers   []string // every user who used a slot, restored slots included
	ChatJID     string   // the waiting chat the invite was sent to
	Sender      string   // that chat's channel identity, which accepting pairs
}

// ErrInviteUnavailable is returned by ConsumeInvite when the token is
// missing, exhausted, or expired.
var ErrInviteUnavailable = errors.New("invite unavailable")

// ErrInviteRefUnknown is returned when a ref matches no live invite.
var ErrInviteRefUnknown = errors.New("invite ref not found")

// The attributes an invite item carries. `ref` IS the sort key. `expires_at`
// is ABSENT on an invite minted with no --expires: absent is the only null
// this model has.
const (
	attrInvIssuedBySub = "issued_by_sub"
	attrInvMaxUses     = "max_uses"
	attrInvUsedCount   = "used_count"
	attrInvRedeemers   = "redeemers"
	attrInvChatJID     = "chat_jid"
	attrInvSender      = "sender"
)

// inviteKey is the coordinate of one invite.
func inviteKey(ref string) (objstore.Key, error) {
	if ref == "" {
		return objstore.Key{}, errors.New("invite carries no ref, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerOnbod, Sort: ref}, nil
}

// inviteFrom renders one stored item as the row a caller reads. The two COUNTS
// are read strictly: a max_uses read as 0 would refuse every redemption and a
// used_count read as 0 would allow an unlimited number. The two INSTANTS are
// read leniently: an unparseable expires_at reads as already expired, which
// fails closed.
func inviteFrom(it objstore.Item) (*Invite, error) {
	maxUses, err := schema.IntAttr(schema.Invites, it, attrInvMaxUses)
	if err != nil {
		return nil, err
	}
	usedCount, err := schema.IntAttr(schema.Invites, it, attrInvUsedCount)
	if err != nil {
		return nil, err
	}
	inv := &Invite{
		Ref:         it.Key.Sort,
		TargetGlob:  it.Attrs[schema.AttrInvTargetGlob],
		IssuedBySub: it.Attrs[attrInvIssuedBySub],
		MaxUses:     maxUses,
		UsedCount:   usedCount,
		ChatJID:     it.Attrs[attrInvChatJID],
		Sender:      it.Attrs[attrInvSender],
	}
	if inv.Redeemers, err = redeemersFrom(it); err != nil {
		return nil, err
	}
	inv.IssuedAt, _ = time.Parse(time.RFC3339, it.Attrs[schema.AttrInvIssuedAt])
	if expires, ok := it.Attrs[schema.AttrInvExpiresAt]; ok {
		t, _ := time.Parse(time.RFC3339, expires)
		inv.ExpiresAt = &t
	}
	return inv, nil
}

func redeemersFrom(it objstore.Item) ([]string, error) {
	raw, ok := it.Attrs[attrInvRedeemers]
	if !ok {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("invite %s redeemers: %w", it.Key.Sort, err)
	}
	return out, nil
}

func setRedeemers(attrs map[string]string, redeemers []string) error {
	if len(redeemers) == 0 {
		return nil
	}
	raw, err := json.Marshal(redeemers)
	if err != nil {
		return fmt.Errorf("invite redeemers: %w", err)
	}
	attrs[attrInvRedeemers] = string(raw)
	return nil
}

// invitePut renders a whole invite as the item that stores it: the single
// renderer EVERY writer goes through. Naming them here is what rots; the
// guarantee is that there is one.
// An int is always written, byte for byte what resreg's own entity path does
// (resreg/entity.go itemFor).
func invitePut(inv Invite) (objstore.Write, error) {
	key, err := inviteKey(inv.Ref)
	if err != nil {
		return objstore.Write{}, err
	}
	attrs := map[string]string{
		attrInvMaxUses:   strconv.Itoa(inv.MaxUses),
		attrInvUsedCount: strconv.Itoa(inv.UsedCount),
	}
	schema.SetAttr(attrs, schema.AttrInvTargetGlob, inv.TargetGlob)
	schema.SetAttr(attrs, attrInvIssuedBySub, inv.IssuedBySub)
	schema.SetAttr(attrs, schema.AttrInvIssuedAt, schema.OnbodTS(inv.IssuedAt))
	schema.SetAttr(attrs, attrInvChatJID, inv.ChatJID)
	schema.SetAttr(attrs, attrInvSender, inv.Sender)
	if inv.ExpiresAt != nil {
		attrs[schema.AttrInvExpiresAt] = schema.OnbodTS(*inv.ExpiresAt)
	}
	if err := setRedeemers(attrs, inv.Redeemers); err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Put, Entity: schema.Invites, Key: key, Attrs: attrs,
	}, nil
}

// MintInvite validates an invite's fields and generates its bearer, returning
// the row to store and the raw token to hand back exactly once. It is separate
// from the write so onbod's REST handler shares the validity rule.
func MintInvite(targetGlob, issuedBySub string, maxUses int, expiresAt *time.Time) (Invite, string, error) {
	if targetGlob == "" {
		return Invite{}, "", errors.New("target_glob required")
	}
	// Strip the trailing slash (subworld-create mode) before validating.
	check := strings.TrimSuffix(targetGlob, "/")
	if check == "" {
		check = "/"
	}
	if check != "/" && !groupfolder.IsValidFolder(check) {
		return Invite{}, "", fmt.Errorf("invalid target_glob %q", targetGlob)
	}
	if issuedBySub == "" {
		return Invite{}, "", errors.New("issued_by_sub required")
	}
	if maxUses < 1 {
		maxUses = 1
	}
	token := core.GenHexToken()
	return Invite{
		Ref:         schema.TokenRef(token),
		TargetGlob:  targetGlob,
		IssuedBySub: issuedBySub,
		IssuedAt:    time.Now().UTC(),
		ExpiresAt:   expiresAt,
		MaxUses:     maxUses,
	}, token, nil
}

// InsertInviteInto buffers a minted invite on the caller's write set. The write
// is create-if-absent and its refusal is an ERROR: a ref is 256 bits of hash,
// so a collision means two callers minted the same bearer, and overwriting
// would revoke the first one's live invite.
func InsertInviteInto(s *store.Store, ws *store.WriteSet, inv Invite, refused error) error {
	w, err := inviteCreateWrite(inv)
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, w)
}

// inviteCreateWrite renders a minted invite as the write that stores it, for
// both sinks that store one.
func inviteCreateWrite(inv Invite) (objstore.Write, error) {
	w, err := invitePut(inv)
	if err != nil {
		return objstore.Write{}, err
	}
	w.Cond = objstore.Cond{Item: objstore.ItemAbsent}
	return w, nil
}

func errInviteRefTaken(ref string) error {
	return fmt.Errorf("an invite already exists at ref %s", ref)
}

// CreateInvite mints an invite and returns the row plus the raw bearer, shown
// to the caller exactly once and never stored.
func CreateInvite(s *store.Store, targetGlob, issuedBySub string, maxUses int, expiresAt *time.Time) (*Invite, string, error) {
	inv, token, err := MintInvite(targetGlob, issuedBySub, maxUses, expiresAt)
	if err != nil {
		return nil, "", err
	}
	stored, err := s.TryWriteAudited(func() ([]objstore.Write, audit.Event, error) {
		w, err := inviteCreateWrite(inv)
		if err != nil {
			return nil, audit.Event{}, err
		}
		return []objstore.Write{w}, audit.Event{
			Category: audit.CategoryAuthN,
			Action:   "invite.create",
			Actor:    "user:" + issuedBySub,
			ActorSub: issuedBySub,
			Surface:  audit.SurfaceGateway,
			Resource: "invites/" + inv.Ref[:8],
			Outcome:  audit.OutcomeOK,
			ParamsSummary: map[string]any{
				"target_glob": targetGlob,
				"max_uses":    inv.MaxUses,
			},
		}, nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("store the invite: %w", err)
	}
	if !stored {
		return nil, "", errInviteRefTaken(inv.Ref)
	}
	return &inv, token, nil
}

// readInvite is the point lookup behind every ref-addressed operation, so
// "which invite is this" cannot mean one thing to the reader and another to
// the redemption. A ref that matches nothing is ErrInviteRefUnknown.
func readInvite(ctx context.Context, s *store.Store, ref string) (*Invite, error) {
	key, err := inviteKey(ref)
	if err != nil {
		return nil, err
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Invites, Partition: key.Partition,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		return nil, fmt.Errorf("read invite %s: %w", ref, err)
	}
	if len(items) == 0 {
		return nil, ErrInviteRefUnknown
	}
	return inviteFrom(items[0])
}

// GetInvite resolves the raw bearer token presented at redemption to its row.
func GetInvite(s *store.Store, token string) (*Invite, error) {
	return readInvite(context.Background(), s, schema.TokenRef(token))
}

// ListInvites reads every invite, newest first, optionally narrowed to one
// issuer. The order is an ATTRIBUTE's, so it is applied here over a
// whole-collection read.
func ListInvites(s *store.Store, forIssuer string) ([]Invite, error) {
	var where []objstore.Cmp
	if forIssuer != "" {
		where = append(where, objstore.Cmp{
			Attr: attrInvIssuedBySub, Op: objstore.Eq, Value: forIssuer})
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Invites, Partition: schema.OwnerOnbod, Where: where,
	})
	if err != nil {
		return nil, fmt.Errorf("read the invites: %w", err)
	}
	out := make([]Invite, 0, len(items))
	for _, it := range items {
		inv, err := inviteFrom(it)
		if err != nil {
			return nil, err
		}
		out = append(out, *inv)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].IssuedAt.After(out[j].IssuedAt) })
	return out, nil
}

// RevokeInviteByRefInto buffers the deletion of the invite identified by ref
// (TokenRef) on the caller's write set: ref IS the coordinate (I1), so this is
// a direct delete. It is conditioned on the invite being there, so a caller
// cannot mistake a no-op for a revocation; refused is the "no such ref" the
// surface answers.
func RevokeInviteByRefInto(s *store.Store, ws *store.WriteSet, ref string, refused error) error {
	w, err := inviteRevokeWrite(ref)
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, w)
}

// inviteRevokeWrite renders the revocation of one ref. The condition is what
// makes an unknown ref answerable.
func inviteRevokeWrite(ref string) (objstore.Write, error) {
	key, err := inviteKey(ref)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Delete, Entity: schema.Invites, Key: key,
		Cond: objstore.Cond{Item: objstore.ItemPresent},
	}, nil
}

// RevokeInviteByRef is RevokeInviteByRefInto with an audit row of its own, for
// the CLI and the chat command.
func RevokeInviteByRef(s *store.Store, ref string) error {
	revoked, err := s.TryWriteAudited(func() ([]objstore.Write, audit.Event, error) {
		w, err := inviteRevokeWrite(ref)
		if err != nil {
			return nil, audit.Event{}, err
		}
		return []objstore.Write{w}, s.AuditEvent(audit.CategoryAuthN, "invite.revoke",
			"invites/"+ref[:min(len(ref), 8)], ""), nil
	})
	if err != nil {
		return fmt.Errorf("revoke invite %s: %w", ref, err)
	}
	if !revoked {
		return ErrInviteRefUnknown
	}
	return nil
}

// ConsumeInviteNoGrant claims one use without writing an ACL row.
func ConsumeInviteNoGrant(s *store.Store, token, userSub string) (*Invite, error) {
	return consumeInvite(s, token, userSub)
}

// usedCountWrite is the compare-and-swap that moves an invite's counter, and
// the single renderer of it: a redemption and its reversal have to agree about
// what a lost race looks like. The condition is the value the caller's own
// read saw (objstore.Increment says why a string attribute has no in-place
// increment).
func usedCountWrite(key objstore.Key, was, next int) objstore.Write {
	return objstore.Write{
		Op: objstore.Update, Entity: schema.Invites, Key: key,
		Attrs: map[string]string{attrInvUsedCount: strconv.Itoa(next)},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: attrInvUsedCount, Op: objstore.Eq, Value: strconv.Itoa(was)},
		}},
	}
}

// RestoreInvite reverses a ConsumeInviteNoGrant, releasing one use, when the
// caller's downstream grant write to routd.db fails: without it the invite is
// burned with no grant and the user is locked out. It goes through the counter
// PROTOCOL so a lost race cannot become a lost decrement. `!= 0` because the
// counter is never negative.
func RestoreInvite(s *store.Store, token string) error {
	key, err := inviteKey(schema.TokenRef(token))
	if err != nil {
		return err
	}
	// A refusal is NOT an error: the counter is already zero.
	if _, _, err := s.IncrementEntity(context.Background(), schema.Invites, key,
		attrInvUsedCount, -1,
		[]objstore.Cmp{{Attr: attrInvUsedCount, Op: objstore.Ne, Value: "0"}}, nil); err != nil {
		return fmt.Errorf("release a use of invite %s: %w", key.Sort, err)
	}
	return nil
}

func consumeInvite(s *store.Store, token, userSub string) (*Invite, error) {
	if userSub == "" {
		return nil, errors.New("user_sub required")
	}
	ctx := context.Background()
	ref := schema.TokenRef(token)
	key, err := inviteKey(ref)
	if err != nil {
		return nil, err
	}
	// These checks decide whether this caller has anything to race for; the
	// counter's condition below decides the race.
	inv, err := readInvite(ctx, s, ref)
	if err != nil {
		if errors.Is(err, ErrInviteRefUnknown) {
			return nil, ErrInviteUnavailable
		}
		return nil, err
	}
	now := time.Now().UTC()
	if inv.UsedCount >= inv.MaxUses {
		return nil, ErrInviteUnavailable
	}
	if inv.ExpiresAt != nil && !inv.ExpiresAt.After(now) {
		return nil, ErrInviteUnavailable
	}

	// The claim is the one write that may refuse; winning it is what gives
	// this caller the right to everything below.
	ws := &store.WriteSet{}
	claim := usedCountWrite(key, inv.UsedCount, inv.UsedCount+1)
	if !slices.Contains(inv.Redeemers, userSub) {
		inv.Redeemers = append(inv.Redeemers, userSub)
	}
	if err := setRedeemers(claim.Attrs, inv.Redeemers); err != nil {
		return nil, err
	}
	if err := ws.AddGuarded(ErrInviteUnavailable, claim); err != nil {
		return nil, err
	}

	// The row the caller gets back is the row AFTER the claim.
	inv.UsedCount++

	// Subgroup-create invites (trailing slash) grant no folder access: the
	// folder does not exist until the username picker names it. What they DO
	// record is the parent subtree, the authority handleCreateWorld derives
	// the parent folder from; a `pending_target` cookie was forgeable (BUGS
	// F50). The redemption is onbod-owned.
	if strings.HasSuffix(inv.TargetGlob, "/") {
		at, err := redemptionNowStamp()
		if err != nil {
			return nil, err
		}
		w, err := RedemptionWrite(userSub, at, inv.TargetGlob, inv.IssuedBySub, inv.ChatJID)
		if err != nil {
			return nil, err
		}
		ws.Add(w)
	}

	_, rec := audit.WriteFor(audit.Event{
		Category: audit.CategoryAuthN,
		Action:   "invite.consume",
		Actor:    "user:" + userSub,
		ActorSub: userSub,
		Surface:  audit.SurfaceGateway,
		Resource: "invites/" + ref[:8],
		Outcome:  audit.OutcomeOK,
		ParamsSummary: map[string]any{
			"target_glob": inv.TargetGlob,
			"used_count":  inv.UsedCount,
		},
	})
	if err := s.Apply(ctx, ws, rec); err != nil {
		return nil, err
	}
	return inv, nil
}

// --- the archive lane (SECURITY.md) ----------------

// ArchiveInviteRow is one row of the archive's invites document: InvitesRow's
// shape (resreg/resources/invites.go) with Ref emitted. The config manifest
// hides Ref; the archive's UPSERT lane needs it as the conflict key.
type ArchiveInviteRow struct {
	Ref         string   `yaml:"ref"`
	TargetGlob  string   `yaml:"target_glob"`
	IssuedBySub string   `yaml:"issued_by_sub"`
	IssuedAt    string   `yaml:"issued_at"`
	ExpiresAt   string   `yaml:"expires_at,omitempty"`
	MaxUses     int      `yaml:"max_uses"`
	UsedCount   int      `yaml:"used_count"`
	Redeemers   []string `yaml:"redeemers,omitempty"`
	ChatJID     string   `yaml:"chat_jid,omitempty"`
	Sender      string   `yaml:"sender,omitempty"`
}

// ArchiveInvitePut renders one archive row as the item that stores it, through
// the raw attributes rather than Invite: the archive holds the instants as the
// TEXT they are stored as, and a parse round trip would silently rewrite them.
func ArchiveInvitePut(r ArchiveInviteRow) (objstore.Write, error) {
	key, err := inviteKey(r.Ref)
	if err != nil {
		return objstore.Write{}, err
	}
	attrs := map[string]string{
		attrInvMaxUses:   strconv.Itoa(r.MaxUses),
		attrInvUsedCount: strconv.Itoa(r.UsedCount),
	}
	schema.SetAttr(attrs, schema.AttrInvTargetGlob, r.TargetGlob)
	schema.SetAttr(attrs, attrInvIssuedBySub, r.IssuedBySub)
	schema.SetAttr(attrs, schema.AttrInvIssuedAt, r.IssuedAt)
	schema.SetAttr(attrs, schema.AttrInvExpiresAt, r.ExpiresAt)
	schema.SetAttr(attrs, attrInvChatJID, r.ChatJID)
	schema.SetAttr(attrs, attrInvSender, r.Sender)
	if err := setRedeemers(attrs, r.Redeemers); err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Put, Entity: schema.Invites, Key: key, Attrs: attrs,
	}, nil
}

// readArchiveInvites is the whole collection as the archive spells it, in ref
// order.
func readArchiveInvites(ctx context.Context, s *store.Store) ([]ArchiveInviteRow, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Invites, Partition: schema.OwnerOnbod})
	if err != nil {
		return nil, fmt.Errorf("query invites: %w", err)
	}
	out := make([]ArchiveInviteRow, 0, len(items))
	for _, it := range items {
		maxUses, err := schema.IntAttr(schema.Invites, it, attrInvMaxUses)
		if err != nil {
			return nil, err
		}
		usedCount, err := schema.IntAttr(schema.Invites, it, attrInvUsedCount)
		if err != nil {
			return nil, err
		}
		redeemers, err := redeemersFrom(it)
		if err != nil {
			return nil, err
		}
		out = append(out, ArchiveInviteRow{
			Ref:         it.Key.Sort,
			TargetGlob:  it.Attrs[schema.AttrInvTargetGlob],
			IssuedBySub: it.Attrs[attrInvIssuedBySub],
			IssuedAt:    it.Attrs[schema.AttrInvIssuedAt],
			ExpiresAt:   it.Attrs[schema.AttrInvExpiresAt],
			MaxUses:     maxUses,
			UsedCount:   usedCount,
			Redeemers:   redeemers,
			ChatJID:     it.Attrs[attrInvChatJID],
			Sender:      it.Attrs[attrInvSender],
		})
	}
	return out, nil
}

// ExportInvites reads every invite with its ref hash-at-rest coordinate.
func ExportInvites(ctx context.Context, s *store.Store) ([]ArchiveInviteRow, error) {
	rows, err := readArchiveInvites(ctx, s)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows, nil
}

// ImportInvites writes by ref and never replaces (ImportRouteTokens' reason):
// an invite's content never changes once issued, and used_count moves via
// redemption, not restore. It performs NO gating. The present set is read
// first (ImportOnboarding's reason): a batch is all-or-nothing, so one
// create-if-absent that lost would refuse every row riding with it.
func ImportInvites(ctx context.Context, s *store.Store, rows []ArchiveInviteRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	have, err := readArchiveInvites(ctx, s)
	if err != nil {
		return 0, err
	}
	seen := make(map[string]bool, len(have)+len(rows))
	for _, r := range have {
		seen[r.Ref] = true
	}
	writes := make([]objstore.Write, 0, len(rows))
	for _, r := range rows {
		if seen[r.Ref] {
			continue
		}
		seen[r.Ref] = true
		w, err := ArchiveInvitePut(r)
		if err != nil {
			return 0, fmt.Errorf("insert invite %s: %w", r.Ref, err)
		}
		w.Cond = objstore.Cond{Item: objstore.ItemAbsent}
		writes = append(writes, w)
	}
	if _, err := s.ApplyInChunks(ctx, "import the invites", writes); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// CountInvites counts every invite: the proven-empty-target gate's onbod-side
// twin of CountRouteTokens.
func CountInvites(ctx context.Context, s *store.Store) (int, error) {
	rows, err := readArchiveInvites(ctx, s)
	return len(rows), err
}
