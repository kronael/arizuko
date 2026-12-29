package routes

// route_tokens.go holds every read and write of `route_tokens`: one item per
// ingress credential, addressed by hex(sha256(token)).
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd). The digest is the only
// field that can be the coordinate: krons carries 43 rows over 27 distinct
// jids, so a key on the jid would collide 16 live credentials onto one item
// (BUGS L260). Every read that is not a resolution scans the partition (43
// items); the two hot-path reads, LookupRouteToken and PeekPairing, are exact
// key reads.
//
// `kind` IS ALWAYS WRITTEN: it is the resource's own row filter (`kind =
// 'route'`), and an ABSENT attribute answers no comparison, so a row that left
// it off would be invisible to export and untouched by apply.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const (
	AttrTokCreatedAt = "created_at"
	attrTokContext   = "context"
)

// RouteToken maps a bearer token to a single inbound JID + admin folder (spec
// ROUTING.md). JID kind is encoded in the prefix: `web:<folder>[/<suffix>]` for
// anonymous web chat, `hook:<folder>/<source>[...]` for labeled webhook ingest.
// owner_folder bounds revocation and may diverge from the folder embedded in
// the JID.
type RouteToken struct {
	JID         string
	OwnerFolder string
	CreatedAt   time.Time
	// Context is the optional issuer-authored per-link processing
	// instructions (ROUTING.md context).
	Context string
	// TargetFolder is the folder the token DELIVERS to, recorded by the mint.
	// Empty for a token minted before the mint recorded it; Folder falls back
	// to the JID grammar for those.
	TargetFolder string
}

// Folder returns the folder the token delivers to. The mint records the target
// (ROUTING.md); the JID grammar answers only for a token whose mint did not,
// because a suffixed JID is ambiguous: `web:t/sfx` reads as folder `t/sfx`,
// and `hook:a/b/c` reads as folder `a/b`.
func (t RouteToken) Folder() string {
	if t.TargetFolder != "" {
		return t.TargetFolder
	}
	return groupfolder.JidFolder(t.JID)
}

// ErrRouteTokenTargetTaken reports a mint whose JID already delivers to a
// different folder. A JID names ONE chat, so two folders must never mint the
// same JID: resolution reads target_folder back by JID and could not choose.
var ErrRouteTokenTargetTaken = errors.New("jid already delivers to a different folder")

// The JID-derived kind of a route token: which inbound surface its JID names.
// Distinct from the stored `kind` attribute, AttrTokKind.
const (
	RouteTokenJIDKindChat = "chat"
	RouteTokenJIDKindHook = "hook"
)

func RouteTokenKey(rawToken string) (objstore.Key, error) {
	if rawToken == "" {
		return objstore.Key{}, errors.New("route token is empty, so it has no coordinate")
	}
	return objstore.Key{Partition: schema.OwnerRoutd, Sort: schema.TokenRef(rawToken)}, nil
}

func routeTokenFrom(it objstore.Item) RouteToken {
	t := RouteToken{
		JID:          it.Attrs[schema.AttrTokJID],
		OwnerFolder:  it.Attrs[schema.AttrTokOwnerFolder],
		TargetFolder: it.Attrs[schema.AttrTokTargetFolder],
		Context:      it.Attrs[attrTokContext],
	}
	t.CreatedAt, _ = time.Parse(core.TSLayout, it.Attrs[AttrTokCreatedAt])
	return t
}

func routeTokensOfKind(ctx context.Context, q store.EntityQuerier, kind string) ([]objstore.Item, error) {
	items, err := q.Query(ctx, objstore.Query{
		Entity: schema.RouteTokens, Partition: schema.OwnerRoutd,
		Where: []objstore.Cmp{{Attr: schema.AttrTokKind, Op: objstore.Eq, Value: kind}},
	})
	if err != nil {
		return nil, fmt.Errorf("read route tokens: %w", err)
	}
	return items, nil
}

// SweepRouteTokens deletes the tokens of kind created before cutoff and answers
// how many there were.
func SweepRouteTokens(ctx context.Context, s *store.Store, kind string, cutoff time.Time) (int, error) {
	items, err := routeTokensOfKind(ctx, s.Obj(), kind)
	if err != nil {
		return 0, err
	}
	var writes []objstore.Write
	for _, it := range items {
		if it.Attrs[AttrTokCreatedAt] < core.TS(cutoff) {
			writes = append(writes, objstore.Write{Op: objstore.Delete, Entity: schema.RouteTokens, Key: it.Key})
		}
	}
	return s.ApplyInChunks(ctx, "sweep the expired "+kind+" tokens", writes)
}

// GenRouteToken returns a 256-bit base64url-encoded random token. The raw token
// is returned to the caller exactly once; only the sha256 hash is persisted.
func GenRouteToken() string {
	var b [32]byte
	// rand.Read always fills b and returns a nil error.
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// RouteTokenJIDKind returns "chat" for web: jids, "hook" for hook: jids, ""
// otherwise.
func RouteTokenJIDKind(jid string) string {
	switch {
	case strings.HasPrefix(jid, "web:"):
		return RouteTokenJIDKindChat
	case strings.HasPrefix(jid, "hook:"):
		return RouteTokenJIDKindHook
	default:
		return ""
	}
}

// CheckRouteTokenTarget rejects a mint that would bind an existing JID to a
// second delivery folder. A row whose mint recorded no target never conflicts.
// Both mint paths call it, so one function holds the rule.
func CheckRouteTokenTarget(ctx context.Context, s objstore.Store, jid, target string) error {
	items, err := routeTokensOfKind(ctx, s, schema.RouteTokenKindRoute)
	if err != nil {
		return err
	}
	for _, it := range items {
		other := it.Attrs[schema.AttrTokTargetFolder]
		if it.Attrs[schema.AttrTokJID] == jid && other != "" && other != target {
			return fmt.Errorf("%w: %s delivers to %s", ErrRouteTokenTargetTaken, jid, other)
		}
	}
	return nil
}

// RouteTokenTargetByJID returns the folder a web:/hook: JID delivers to, or ""
// when no token records one; callers fall back to groupfolder.JidFolder. It is
// the single reader every folder-from-JID path goes through, and
// CheckRouteTokenTarget keeps a JID bound to ONE folder, so the first answer
// is the whole answer.
func RouteTokenTargetByJID(ctx context.Context, s objstore.Store, jid string) (string, error) {
	items, err := objstore.IndexItems(ctx, s, schema.IndexPartition("route_tokens/jid", jid), objstore.KeyPredicate{}, 0)
	if err != nil {
		return "", err
	}
	for _, it := range items {
		if it.Attrs[schema.AttrTokKind] == schema.RouteTokenKindRoute && it.Attrs[schema.AttrTokJID] == jid && it.Attrs[schema.AttrTokTargetFolder] != "" {
			return it.Attrs[schema.AttrTokTargetFolder], nil
		}
	}
	return "", nil
}

func RouteTokenPut(rawToken string, t RouteToken, kind string) (objstore.Write, error) {
	key, err := RouteTokenKey(rawToken)
	if err != nil {
		return objstore.Write{}, err
	}
	ts := t.CreatedAt
	if ts.IsZero() {
		ts = time.Now()
	}
	attrs := map[string]string{
		schema.AttrTokJID:  t.JID,
		AttrTokCreatedAt:   core.TS(ts),
		schema.AttrTokKind: kind,
	}
	schema.SetAttr(attrs, schema.AttrTokOwnerFolder, t.OwnerFolder)
	schema.SetAttr(attrs, schema.AttrTokTargetFolder, t.TargetFolder)
	schema.SetAttr(attrs, attrTokContext, t.Context)
	return objstore.Write{Op: objstore.Put, Entity: schema.RouteTokens, Key: key, Attrs: attrs}, nil
}

// InsertRouteToken persists a new token. The caller chooses the raw token (via
// GenRouteToken) and returns it to the user; the store retains only
// sha256(raw). Every mint MUST set TargetFolder: only the mint knows it, and a
// token carrying none reads back through the ambiguous JID grammar (ROUTING.md
// § Resolution).
func InsertRouteToken(s *store.Store, rawToken string, t RouteToken) error {
	if rawToken == "" {
		return fmt.Errorf("empty token")
	}
	if t.JID == "" || t.OwnerFolder == "" {
		return fmt.Errorf("jid and owner_folder required")
	}
	if RouteTokenJIDKind(t.JID) == "" {
		return fmt.Errorf(`jid must start with "web:" or "hook:"`)
	}
	ctx := context.Background()
	if err := CheckRouteTokenTarget(ctx, s.Obj(), t.JID, t.TargetFolder); err != nil {
		return err
	}
	w, err := RouteTokenPut(rawToken, t, schema.RouteTokenKindRoute)
	if err != nil {
		return err
	}
	ev := s.AuditEvent(audit.CategoryChannel, "route_token.mint", "route_tokens/"+t.JID, t.OwnerFolder)
	ev.ParamsSummary = map[string]any{
		"owner_folder": t.OwnerFolder,
		"jid_kind":     RouteTokenJIDKind(t.JID),
	}
	return s.WriteAudited(func() ([]objstore.Write, audit.Event, error) {
		return []objstore.Write{w}, ev, nil
	})
}

func RouteTokenItem(ctx context.Context, s objstore.Store, rawToken, kind string) (objstore.Item, bool, error) {
	key, err := RouteTokenKey(rawToken)
	if err != nil {
		return objstore.Item{}, false, err
	}
	items, err := s.Query(ctx, objstore.Query{
		Entity: schema.RouteTokens, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		return objstore.Item{}, false, fmt.Errorf("resolve route token: %w", err)
	}
	if len(items) == 0 || items[0].Attrs[schema.AttrTokKind] != kind {
		return objstore.Item{}, false, nil
	}
	return items[0], true, nil
}

// LookupRouteToken resolves a raw DELIVERY bearer token to its row. (zero,
// false) when the token is unknown or is not a route-kind row: a pairing token
// (ROUTING.md) never resolves here.
func LookupRouteToken(s *store.Store, rawToken string) (RouteToken, bool) {
	it, ok, err := RouteTokenItem(context.Background(), s.Obj(), rawToken, schema.RouteTokenKindRoute)
	if err != nil || !ok {
		return RouteToken{}, false
	}
	return routeTokenFrom(it), true
}

// ListRouteTokens returns the DELIVERY tokens owned by ownerFolder, newest
// first. Pairing rows are excluded: enumerating ten-minute bearer attempts is
// surface nobody needs (ROUTING.md).
func ListRouteTokens(s *store.Store, ownerFolder string) []RouteToken {
	items, err := routeTokensOfKind(context.Background(), s.Obj(), schema.RouteTokenKindRoute)
	if err != nil {
		return nil
	}
	var out []RouteToken
	for _, it := range items {
		if it.Attrs[schema.AttrTokOwnerFolder] != ownerFolder {
			continue
		}
		out = append(out, routeTokenFrom(it))
	}
	slices.SortFunc(out, func(a, b RouteToken) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out
}

// RouteTokenOwner returns the owner_folder of the DELIVERY token with this jid.
// The owner is an ATTRIBUTE of the row, never parsed back out of the JID:
// `web:<folder>/<suffix>` parses to `<folder>/<suffix>`, which is not a folder
// and matches no row (BUGS L52).
func RouteTokenOwner(s *store.Store, jid string) (string, bool) {
	items, err := routeTokensOfKind(context.Background(), s.Obj(), schema.RouteTokenKindRoute)
	if err != nil {
		return "", false
	}
	for _, it := range items {
		if it.Attrs[schema.AttrTokJID] == jid {
			return it.Attrs[schema.AttrTokOwnerFolder], true
		}
	}
	return "", false
}

// RevokeRouteToken deletes DELIVERY tokens with the given jid owned by
// ownerFolder. Returns (true, nil) if at least one went, (false, nil) when no
// matching row existed. ACL scope: the caller's `owner_folder` MUST match;
// agents in folder A cannot revoke folder B's tokens.
func RevokeRouteToken(s *store.Store, jid, ownerFolder string) (bool, error) {
	ctx := context.Background()
	items, err := routeTokensOfKind(ctx, s.Obj(), schema.RouteTokenKindRoute)
	if err != nil {
		return false, err
	}
	var writes []objstore.Write
	for _, it := range items {
		if it.Attrs[schema.AttrTokJID] != jid || it.Attrs[schema.AttrTokOwnerFolder] != ownerFolder {
			continue
		}
		writes = append(writes, objstore.Write{
			Op: objstore.Delete, Entity: schema.RouteTokens, Key: it.Key,
		})
	}
	if len(writes) == 0 {
		return false, nil
	}

	if _, err := s.ApplyInChunks(ctx, "revoke "+jid, writes); err != nil {
		return false, err
	}
	ev := s.AuditEvent(audit.CategoryChannel, "route_token.revoke", "route_tokens/"+jid, ownerFolder)
	_, rec := audit.WriteFor(ev)
	if err := s.WriteEntities(ctx, nil, rec); err != nil {
		return true, err
	}
	return true, nil
}

// ArchiveRouteTokenRow is one row of the archive's route_tokens document:
// RouteTokensRow's shape (resreg/resources/route_tokens.go) plus TokenHash, the
// verifier the config manifest never carries. Restricted to kind='route' at
// read time: a pairing token has no archival value, and reviving one is
// actively harmful.
type ArchiveRouteTokenRow struct {
	TokenHash    string `yaml:"token_hash"`
	JID          string `yaml:"jid"`
	OwnerFolder  string `yaml:"owner_folder"`
	TargetFolder string `yaml:"target_folder,omitempty"`
	CreatedAt    string `yaml:"created_at"`
	Context      string `yaml:"context,omitempty"`
}

// ExportRouteTokens reads every kind='route' row with its token_hash verifier,
// which IS the item's coordinate, already in the form YAML carries.
func ExportRouteTokens(ctx context.Context, s *store.Store) ([]ArchiveRouteTokenRow, error) {
	items, err := routeTokensOfKind(ctx, s.Obj(), schema.RouteTokenKindRoute)
	if err != nil {
		return nil, err
	}
	out := make([]ArchiveRouteTokenRow, 0, len(items))
	for _, it := range items {
		t := routeTokenFrom(it)
		out = append(out, ArchiveRouteTokenRow{
			TokenHash:    it.Key.Sort,
			JID:          t.JID,
			OwnerFolder:  t.OwnerFolder,
			TargetFolder: t.TargetFolder,
			CreatedAt:    it.Attrs[AttrTokCreatedAt],
			Context:      t.Context,
		})
	}
	slices.SortFunc(out, func(a, b ArchiveRouteTokenRow) int { return strings.Compare(a.JID, b.JID) })
	return out, nil
}

// ImportRouteTokens writes each row create-if-absent by token_hash: a route
// token's content never legitimately changes once minted. Every imported row's
// kind is forced to 'route'; this function never writes a pairing token. It
// performs NO gating (SECURITY.md (2)): that is
// `apply` orchestration in cmd/arizuko. The rows already there are read
// FIRST and left out of the batch: a batch is all-or-nothing, so one
// create-if-absent whose item exists would refuse every other write.
func ImportRouteTokens(ctx context.Context, s *store.Store, rows []ArchiveRouteTokenRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	have, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.RouteTokens, Partition: schema.OwnerRoutd})
	if err != nil {
		return 0, fmt.Errorf("read the route tokens already there: %w", err)
	}
	seen := make(map[string]bool, len(have)+len(rows))
	for _, it := range have {
		seen[it.Key.Sort] = true
	}
	writes := make([]objstore.Write, 0, len(rows))
	for _, r := range rows {
		if r.TokenHash == "" {
			return 0, fmt.Errorf("route_token %s: no token_hash, which is its coordinate", r.JID)
		}
		if seen[r.TokenHash] {
			continue
		}
		seen[r.TokenHash] = true
		attrs := map[string]string{
			schema.AttrTokJID:  r.JID,
			AttrTokCreatedAt:   r.CreatedAt,
			schema.AttrTokKind: schema.RouteTokenKindRoute,
		}
		schema.SetAttr(attrs, schema.AttrTokOwnerFolder, r.OwnerFolder)
		schema.SetAttr(attrs, schema.AttrTokTargetFolder, r.TargetFolder)
		schema.SetAttr(attrs, attrTokContext, r.Context)
		writes = append(writes, objstore.Write{
			Op: objstore.Put, Entity: schema.RouteTokens,
			Key:   objstore.Key{Partition: schema.OwnerRoutd, Sort: r.TokenHash},
			Attrs: attrs,
			Cond:  objstore.Cond{Item: objstore.ItemAbsent},
		})
	}
	if _, err := s.ApplyInChunks(ctx, "import route tokens", writes); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// CountRouteTokens counts EVERY item, kind='route' and kind='pair' alike: the
// proven-empty-target gate (SECURITY.md (2)) wants a
// genuinely fresh table, not merely zero route-kind rows.
func CountRouteTokens(ctx context.Context, s *store.Store) (int, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.RouteTokens, Partition: schema.OwnerRoutd})
	if err != nil {
		return 0, err
	}
	return len(items), nil
}

// MintRouteTokenInto mints a DELIVERY token for jid, buffers the write on the
// caller's write set and returns the raw bearer ONCE; only its digest is
// stored. It is routd's `/v1/route_tokens` minter, where InsertRouteToken
// would record the mint twice. The bearer is generated here and handed back
// before anything is written. It is IssuePairingLink's delivery twin; both
// render through routeTokenPut. target is the folder the token DELIVERS to:
// the JID grammar cannot recover it once a suffix is present (ROUTING.md), so
// the mint is the only place it is known.
func MintRouteTokenInto(ctx context.Context, s *store.Store, ws *store.WriteSet, jid, ownerFolder,
	targetFolder, linkContext string) (string, error) {
	if jid == "" {
		return "", errors.New("route token: jid required")
	}
	if err := CheckRouteTokenTarget(ctx, s.Obj(), jid, targetFolder); err != nil {
		return "", err
	}
	raw := core.GenHexToken()
	w, err := RouteTokenPut(raw, RouteToken{
		JID: jid, OwnerFolder: ownerFolder, TargetFolder: targetFolder, Context: linkContext,
	}, schema.RouteTokenKindRoute)
	if err != nil {
		return "", fmt.Errorf("route token: mint for %s: %w", jid, err)
	}
	ws.Add(w)
	return raw, nil
}

// RevokeRouteTokenInto buffers the deletion of every DELIVERY token for jid
// owned by ownerFolder and reports whether any was there. The owner_folder
// match IS the containment: a cross-folder revoke answers false rather than
// removing somebody else's bearer. The answer comes from the READ, before one
// write is sent.
//
// ONE JID MAY HOLD SEVERAL TOKENS, and the set goes in WHOLE rather than in
// chunks: a revoke that stopped part-way would leave live bearers behind under
// an audit row saying the jid was revoked. Past objstore.MaxBatchActions the
// batch is refused naming the count, a loud answer; the largest live instance
// holds 43 route tokens over 27 jids (2026-09-07).
func RevokeRouteTokenInto(ctx context.Context, s *store.Store, ws *store.WriteSet,
	jid, ownerFolder string) (bool, error) {
	items, err := routeTokensOfKind(ctx, s.Obj(), schema.RouteTokenKindRoute)
	if err != nil {
		return false, err
	}
	var writes []objstore.Write
	for _, it := range items {
		if it.Attrs[schema.AttrTokJID] != jid || it.Attrs[schema.AttrTokOwnerFolder] != ownerFolder {
			continue
		}
		writes = append(writes, objstore.Write{
			Op: objstore.Delete, Entity: schema.RouteTokens, Key: it.Key,
		})
	}
	if len(writes) == 0 {
		return false, nil
	}
	ws.Add(writes...)
	return true, nil
}
