package invites

// invite_redemptions.go holds every read and write of `invite_redemptions`: one
// item per subgroup invite a person has followed and not yet spent, carrying the
// parent subtree the operator invited them into.
//
// It is the authority handleCreateWorld derives a parent folder from: an item
// the redemption writes is not forgeable by the redeemer, where a
// `pending_target` cookie was (BUGS F50).
//
// The partition is the person and the sort key the instant: every operation
// names the sub, so "my most recent unspent one" is a descending range of ONE
// item. The instant IS the identity, core.TS plus a suffix that keeps two
// redemptions at one nanosecond apart, and `redeemed_at` is not stored again.
// core.TS rather than onbod's twenty-byte instants because this one is
// COMPARED (BUGS L97).
//
// Spending is a claim: the delete's own refusal is the answer, so two
// create-world posts that read one redemption cannot both spend it.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// redemptionSuffixHex is how many hex digits separate two redemptions recorded
// in the same nanosecond.
const redemptionSuffixHex = 8

const attrRedemptionChatJID = "chat_jid"

// RedemptionStampWidth is the width of a redemption's position. Exported
// because the move that carries these rows builds one from a legacy row's id.
const RedemptionStampWidth = schema.TsWidth + 1 + redemptionSuffixHex

// Redemption is one unspent subgroup-invite redemption. `at` is unexported: a
// caller that could name one could spend a redemption it never read, and the
// spend is the authority a world is created under.
type Redemption struct {
	TargetGlob string
	IssuedBy   string
	ChatJID    string // the chat the new world is routed to
	at         string
}

// RedemptionStamp assembles a position from a rendered instant and a suffix, so
// the live writer and the move build one shape.
func RedemptionStamp(ts, suffix string) string { return ts + "-" + suffix }

// redemptionNowStamp is the position a redemption recorded now takes.
func redemptionNowStamp() (string, error) {
	raw := make([]byte, redemptionSuffixHex/2)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("redemption position: %w", err)
	}
	return RedemptionStamp(core.NowTS(), hex.EncodeToString(raw)), nil
}

// redemptionKey is the coordinate of one redemption.
func redemptionKey(userSub, at string) (objstore.Key, error) {
	if userSub == "" {
		return objstore.Key{}, fmt.Errorf("invite redemption carries no user_sub, which is " +
			"half its coordinate")
	}
	if len(at) != RedemptionStampWidth {
		return objstore.Key{}, fmt.Errorf("invite redemption position %q is %d bytes and a "+
			"position is %d; a person's redemptions are read in position order, so a short "+
			"one sorts into the wrong place instead of failing (BUGS L97)",
			at, len(at), RedemptionStampWidth)
	}
	return objstore.Key{Partition: userSub, Sort: at}, nil
}

// LatestRedemption answers a person's most recent unspent subgroup-invite
// redemption, and whether they hold one. Most recent, because a caller holding
// two is answering the invite they just followed. It FAILS CLOSED: an
// unreadable partition is no authority.
func LatestRedemption(ctx context.Context, s *store.Store, userSub string) (Redemption, bool, error) {
	if userSub == "" {
		return Redemption{}, false, nil
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.InviteRedemptions, Partition: userSub,
		Descending: true, Limit: 1,
	})
	if err != nil {
		return Redemption{}, false, fmt.Errorf("read %s's invite redemptions: %w", userSub, err)
	}
	if len(items) == 0 {
		return Redemption{}, false, nil
	}
	return Redemption{
		TargetGlob: items[0].Attrs[schema.AttrRedemptionGlob],
		IssuedBy:   items[0].Attrs["issued_by_sub"],
		ChatJID:    items[0].Attrs[attrRedemptionChatJID],
		at:         items[0].Key.Sort,
	}, true, nil
}

// SpendRedemption consumes the redemption a read produced, and answers whether
// THIS call is the one that spent it: a replay (a resubmitted form, a second
// tab) finds nothing to derive a parent from and creates no second world.
func SpendRedemption(ctx context.Context, s *store.Store, userSub string, r Redemption) (bool, error) {
	key, err := redemptionKey(userSub, r.at)
	if err != nil {
		return false, err
	}
	spent, err := s.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Delete, Entity: schema.InviteRedemptions, Key: key,
		Cond: objstore.Cond{Item: objstore.ItemPresent},
	})
	if err != nil {
		return false, fmt.Errorf("spend %s's redemption: %w", userSub, err)
	}
	return spent, nil
}

// RestoreRedemption puts back a redemption SpendRedemption took for a world
// that was not created.
func RestoreRedemption(ctx context.Context, s *store.Store, userSub string, r Redemption) error {
	w, err := RedemptionWrite(userSub, r.at, r.TargetGlob, r.IssuedBy, r.ChatJID)
	if err != nil {
		return err
	}
	// refused: the redemption is already there, which is what this call wants.
	if _, err := s.TryWriteEntities(ctx, nil, w); err != nil {
		return fmt.Errorf("restore %s's redemption: %w", userSub, err)
	}
	return nil
}

// RedemptionWrite renders the item a consumed subgroup invite records, so the
// live path and the move build one shape.
func RedemptionWrite(userSub, at, targetGlob, issuedBy, chatJID string) (objstore.Write, error) {
	key, err := redemptionKey(userSub, at)
	if err != nil {
		return objstore.Write{}, err
	}
	attrs := map[string]string{}
	schema.SetAttr(attrs, schema.AttrRedemptionGlob, targetGlob)
	schema.SetAttr(attrs, "issued_by_sub", issuedBy)
	schema.SetAttr(attrs, attrRedemptionChatJID, chatJID)
	return objstore.Write{
		Op: objstore.Put, Entity: schema.InviteRedemptions, Key: key, Attrs: attrs,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}, nil
}

// ArchiveRedemptionRow is one unspent redemption in the archive.
type ArchiveRedemptionRow struct {
	UserSub    string `yaml:"user_sub"`
	At         string `yaml:"at"`
	TargetGlob string `yaml:"target_glob"`
	IssuedBy   string `yaml:"issued_by_sub,omitempty"`
	ChatJID    string `yaml:"chat_jid,omitempty"`
}

// ExportRedemptions answers every unspent redemption.
func ExportRedemptions(ctx context.Context, s *store.Store) ([]ArchiveRedemptionRow, error) {
	items, err := objstore.IndexItems(ctx, s.Obj(), schema.InviteRedemptionsIndex, objstore.KeyPredicate{}, 0)
	if err != nil {
		return nil, fmt.Errorf("read invite redemptions: %w", err)
	}
	var rows []ArchiveRedemptionRow
	for _, it := range items {
		rows = append(rows, ArchiveRedemptionRow{
			UserSub: it.Key.Partition, At: it.Key.Sort, TargetGlob: it.Attrs[schema.AttrRedemptionGlob],
			IssuedBy: it.Attrs["issued_by_sub"], ChatJID: it.Attrs[attrRedemptionChatJID],
		})
	}
	return rows, nil
}

// ImportRedemptions writes the rows into a store that holds none.
func ImportRedemptions(ctx context.Context, s *store.Store, rows []ArchiveRedemptionRow) (int, error) {
	var writes []objstore.Write
	for _, r := range rows {
		w, err := RedemptionWrite(r.UserSub, r.At, r.TargetGlob, r.IssuedBy, r.ChatJID)
		if err != nil {
			return 0, err
		}
		writes = append(writes, w)
	}
	return s.ApplyInChunks(ctx, "import the invite redemptions", writes)
}

// MigrateBareRedemptions moves the redemptions onbod recorded under the JWT
// subject (`user:<sub>`) to the bare sub. It is idempotent.
func MigrateBareRedemptions(ctx context.Context, s *store.Store) error {
	items, err := objstore.IndexItems(ctx, s.Obj(), schema.InviteRedemptionsIndex, objstore.KeyPredicate{}, 0)
	if err != nil {
		return fmt.Errorf("bare subs: read invite redemptions: %w", err)
	}
	for _, it := range items {
		bare, ok := strings.CutPrefix(it.Key.Partition, "user:")
		if !ok || bare == "" {
			continue
		}
		// refused: the bare redemption already exists, so the old one is deleted below
		if _, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: schema.InviteRedemptions,
			Key:   objstore.Key{Partition: bare, Sort: it.Key.Sort},
			Attrs: it.Attrs, Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}); err != nil {
			return fmt.Errorf("bare subs: write redemption of %s: %w", bare, err)
		}
		if err := s.WriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Delete, Entity: schema.InviteRedemptions, Key: it.Key,
		}); err != nil {
			return fmt.Errorf("bare subs: drop redemption of %s: %w", it.Key.Partition, err)
		}
	}
	return nil
}
