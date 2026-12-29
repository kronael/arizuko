package routes

// routes.go holds every read and write of `routes`: one item per routing rule,
// addressed by (seq, target, match).
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd). `seq` leads the coordinate
// and is PADDED: a sort key is compared as TEXT, and an unpadded 10 sorts
// before 2. The padding is resreg's own rendering of the field
// (resreg/codec.go).
//
// THE READ ORDER IS (seq, id) AND NOT THE COORDINATE'S: 58 of 58 rules on
// krons sit at seq 0, so among equal seq the INSERTION order decides which
// rule fires. The read sorts after it reads.
//
// `id` IS MINTED, because an entity has no AUTOINCREMENT. It is the handle
// delete_route(id) addresses, a live agent wire contract, and two concurrent
// add_route calls reading `max(id) + 1` would hand one handle to two rules.
// schema.Counters is the compare-and-swap that makes the mint one winner
// (entities.go).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// ErrWebJIDRouted is returned by AddRoute when the operator tries to register
// a chat_jid=web:* predicate. Web JIDs are 1:1 with groups: the gateway
// addresses web:<folder> directly and never consults the route table. The fix
// is to create the group, not add a route.
var ErrWebJIDRouted = fmt.Errorf(
	"web: JIDs are 1:1 with groups; route table does not apply. " +
		"Create the group with register_group instead",
)

// ErrRouteIDAmbiguous reports that two rules carry the id the caller named, so
// nothing was read and nothing was changed. It is a SENTINEL because a surface
// must answer it as a conflict the operator can act on: `store_error` on a 500
// is the silence BUGS `L364` was filed against.
var ErrRouteIDAmbiguous = errors.New("route id names two rules")

// The attributes a route item carries. `seq`, `target` and `match` are the
// coordinate.
const (
	attrRouteID       = "id"
	attrRouteObsMsgs  = "observe_window_messages"
	attrRouteObsChars = "observe_window_chars"
	attrRouteAddedBy  = "added_by"
	attrRouteAddedVia = "added_via"
)

// routeSeqWidth is the width `seq` is padded to inside the coordinate: resreg's
// own padWidth, and a test pins the two together.
const routeSeqWidth = 10

// RouteKey is the coordinate of one rule. A negative or over-wide seq is
// REFUSED rather than padded: "-1" sorts before "0" and then before "-2". A
// value carrying the separator is refused: two rules would address one item.
func RouteKey(r core.Route) (objstore.Key, error) {
	seq, err := padSeq(r.Seq)
	if err != nil {
		return objstore.Key{}, err
	}
	if r.Target == "" {
		return objstore.Key{}, fmt.Errorf("route carries no target, which is part of its "+
			"coordinate (seq=%d match=%q)", r.Seq, r.Match)
	}
	key, err := schema.RoutdKey("route", "seq,target,match", seq, r.Target, r.Match)
	if err != nil {
		return key, err
	}
	if err := core.ValidateRouteTarget(r.Target); err != nil {
		return objstore.Key{}, err
	}
	return key, nil
}

// padSeq renders one seq at the declared width.
func padSeq(seq int) (string, error) {
	if seq < 0 {
		return "", fmt.Errorf("route seq %d is negative, and the coordinate pads to sort in "+
			"numeric order, which padding a negative does not do", seq)
	}
	text := strconv.Itoa(seq)
	if len(text) > routeSeqWidth {
		return "", fmt.Errorf("route seq %d is wider than the %d digits the coordinate pads "+
			"to, so it would sort below every shorter value", seq, routeSeqWidth)
	}
	return strings.Repeat("0", routeSeqWidth-len(text)) + text, nil
}

// RouteFrom reads one item back. A key that does not split into three, or
// whose seq is not a number, is a LOUD fault: the router would dispatch on a
// rule nobody wrote.
func RouteFrom(it objstore.Item) (core.Route, error) {
	parts := strings.SplitN(it.Key.Sort, schema.KeySep, 3)
	if len(parts) != 3 {
		return core.Route{}, fmt.Errorf("route item %q splits into %d parts and its "+
			"coordinate (seq,target,match) has 3", it.Key.Sort, len(parts))
	}
	seq, err := strconv.Atoi(parts[0])
	if err != nil {
		return core.Route{}, fmt.Errorf("route item %q carries seq %q, which is not a "+
			"number: %w", it.Key.Sort, parts[0], err)
	}
	return core.Route{
		Seq:                   seq,
		Target:                parts[1],
		Match:                 parts[2],
		ID:                    int64(attrInt(it, attrRouteID)),
		ObserveWindowMessages: attrInt(it, attrRouteObsMsgs),
		ObserveWindowChars:    attrInt(it, attrRouteObsChars),
	}, nil
}

// attrInt reads one numeric attribute. Absent is zero.
func attrInt(it objstore.Item, name string) int {
	n, err := strconv.Atoi(it.Attrs[name])
	if err != nil {
		return 0
	}
	return n
}

// routeAttrs renders the attributes one rule carries. A zero window is left
// OFF: a stored 0 would read as a cap of nothing rather than no cap. `id` is
// always written; the mint has already chosen it.
func routeAttrs(r core.Route, addedBy, addedVia string) map[string]string {
	attrs := map[string]string{attrRouteID: strconv.FormatInt(r.ID, 10)}
	if r.ObserveWindowMessages != 0 {
		attrs[attrRouteObsMsgs] = strconv.Itoa(r.ObserveWindowMessages)
	}
	if r.ObserveWindowChars != 0 {
		attrs[attrRouteObsChars] = strconv.Itoa(r.ObserveWindowChars)
	}
	schema.SetAttr(attrs, attrRouteAddedBy, addedBy)
	schema.SetAttr(attrs, attrRouteAddedVia, addedVia)
	return attrs
}

// routeItems reads a selection of the partition and turns it into rules, in
// the order the router resolves them. An unreadable item fails the whole read:
// a routing table read half-way dispatches to the wrong folder.
func routeItems(ctx context.Context, s *store.Store, q objstore.Query) ([]core.Route, error) {
	items, err := s.Obj().Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read routes: %w", err)
	}
	out := make([]core.Route, 0, len(items))
	for _, it := range items {
		r, err := RouteFrom(it)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	routeOrder(out)
	return out, nil
}

// routeOrder is `ORDER BY seq, id`: precedence, then the order the rules were
// written in (file header).
func routeOrder(rs []core.Route) {
	slices.SortFunc(rs, func(a, b core.Route) int {
		if a.Seq != b.Seq {
			return a.Seq - b.Seq
		}
		return int(a.ID - b.ID)
	})
}

// allRoutes is the whole table.
func allRoutes(ctx context.Context, s *store.Store) ([]core.Route, error) {
	return routeItems(ctx, s, objstore.Query{Entity: schema.Routes, Partition: schema.OwnerRoutd})
}

func AllRoutes(s *store.Store) []core.Route {
	rs, err := RouteTable(s)
	if err != nil {
		return nil
	}
	return rs
}

// RouteTable is the whole table in the order the router resolves it, and an
// ERROR where AllRoutes answers with a nil table: onbod offers to route a JID
// it finds in no rule, so a table it merely failed to read must not read as
// "this chat goes nowhere".
func RouteTable(s *store.Store) ([]core.Route, error) {
	return allRoutes(context.Background(), s)
}

// MintRouteIDs draws n ids NO rule holds. The counter is the arbiter between two
// concurrent adds — it is a compare-and-swap — and the TABLE is what says which
// numbers are taken, because every writer that STATES an id leaves the counter
// where it was: a restore states the ids it exported (resreg's mintNumbers
// numbers the row set and writes the items directly), and the marinade merge
// stated them by copying items, through no writer at all. A mint that trusted
// the counter alone handed out an id a rule already held, and then routeByID
// refuses BOTH rules and neither can be deleted (BUGS `L365`, `L364`).
//
// The draw is bounded by the rows read: each draw burns one counter value and
// the counter only rises, so at most len(held) draws can land on a held id.
func MintRouteIDs(ctx context.Context, s *store.Store, n int) ([]int64, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Routes, Partition: schema.OwnerRoutd})
	if err != nil {
		return nil, fmt.Errorf("read routes: %w", err)
	}
	held := make(map[int64]bool, len(items))
	for _, it := range items {
		r, err := RouteFrom(it)
		if err != nil {
			return nil, err
		}
		held[r.ID] = true
	}
	out := make([]int64, 0, n)
	for range n + len(held) {
		if len(out) == n {
			return out, nil
		}
		v, err := s.NextNumber(ctx, schema.OwnerRoutd, store.CounterRouteID)
		if err != nil {
			return nil, fmt.Errorf("mint a route id: %w", err)
		}
		if !held[int64(v)] {
			out = append(out, int64(v))
		}
	}
	if len(out) == n {
		return out, nil
	}
	return nil, fmt.Errorf("could not draw %d route id(s) the table does not already hold "+
		"after %d tries; the counter or the table is being written under this call", n, n+len(held))
}

// mintRouteID draws one id no rule holds.
func mintRouteID(ctx context.Context, s *store.Store) (int64, error) {
	ids, err := MintRouteIDs(ctx, s, 1)
	if err != nil {
		return 0, err
	}
	return ids[0], nil
}

// routeByID finds the item one id names. The id is an ATTRIBUTE, so this reads
// the table and compares.
func routeByID(ctx context.Context, s *store.Store, id int64) (objstore.Item, core.Route, bool, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Routes, Partition: schema.OwnerRoutd})
	if err != nil {
		return objstore.Item{}, core.Route{}, false, fmt.Errorf("read routes: %w", err)
	}
	// EVERY item is read, not just up to the first match. An id is a handle the
	// operator and the agent both address a rule by, and it is NOT unique in every
	// live table: sloth carries six ids twice, one sloth rule against one
	// marinade rule, because the 2026-09-18 merge joined two partitions each
	// minted from its own counter (BUGS `L364`, `L335`).
	//
	// Returning the first match deleted the WRONG RULE and said it had deleted the
	// right one: `route rm 37` destroyed `main/main ← room=group/5069669817
	// verb=mention` and left 37 in place, because items arrive in sort-key order
	// and the lower `seq` came first. So an ambiguous id is refused, naming both
	// coordinates. A loud refusal costs an operator one command; the silent
	// version cost a live routing rule.
	var found objstore.Item
	var route core.Route
	ok := false
	for _, it := range items {
		r, err := RouteFrom(it)
		if err != nil {
			return objstore.Item{}, core.Route{}, false, err
		}
		if r.ID != id {
			continue
		}
		if ok {
			return objstore.Item{}, core.Route{}, false, fmt.Errorf(
				"%w: %d names (%q and %q); it is a duplicate this table must not hold, "+
					"so nothing is changed — address the rule by its (seq, target, match) "+
					"coordinate and re-mint the ids (BUGS L364)",
				ErrRouteIDAmbiguous, id, found.Key.Sort, it.Key.Sort)
		}
		found, route, ok = it, r, true
	}
	return found, route, ok, nil
}

// RouteByID answers the rule one id names, and SEPARATES "no such rule" from
// "the table could not be read": an operator told 404 about a route that still
// exists recreates it, and then two rules answer one chat.
func RouteByID(s *store.Store, id int64) (core.Route, bool, error) {
	_, r, ok, err := routeByID(context.Background(), s, id)
	return r, ok, err
}

func RouteByIDVersion(s *store.Store, id int64) (core.Route, bool, objstore.Version, error) {
	var route core.Route
	var found bool
	v, err := objstore.ReadConsistent(context.Background(), s.Obj(), schema.OwnerScope(schema.OwnerRoutd), func(ctx context.Context) error {
		var err error
		_, route, found, err = routeByID(ctx, s, id)
		return err
	})
	return route, found, v, err
}

// putRoute writes one rule create-if-absent, minting an id when the caller
// carries none. It answers the id the rule now holds, whether it minted one or
// found the rule already there: what an idempotent add owes its caller.
func putRoute(ctx context.Context, s *store.Store, r core.Route, addedBy, addedVia string) (int64, error) {
	key, err := RouteKey(r)
	if err != nil {
		return 0, err
	}
	if r.ID == 0 {
		id, err := mintRouteID(ctx, s)
		if err != nil {
			return 0, err
		}
		r.ID = id
	}
	w := objstore.Write{
		Op: objstore.Put, Entity: schema.Routes, Key: key, Attrs: routeAttrs(r, addedBy, addedVia),
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}
	created, err := s.TryWriteEntities(ctx, nil, w)
	if err != nil {
		return 0, err
	}
	if created {
		return r.ID, nil
	}
	// A second id for one rule is a handle that deletes somebody else's rule.
	return routeIDAt(ctx, s, key.Sort)
}

// RouteCreateWrite renders "this rule exists" as a write that CANNOT REFUSE:
// every attribute is an Init, so a rule already there is left as it is. For a
// caller buffering several rules beside a write whose own refusal is an answer
// (AddGitHubSource).
func RouteCreateWrite(r core.Route, addedBy, addedVia string) (objstore.Write, error) {
	key, err := RouteKey(r)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Merge, Entity: schema.Routes, Key: key,
		Init: routeAttrs(r, addedBy, addedVia),
	}, nil
}

func AddRoute(s *store.Store, r core.Route) (int64, error) {
	if MatchesWebJID(r.Match) {
		return 0, ErrWebJIDRouted
	}
	ctx := context.Background()
	key, err := RouteKey(r)
	if err != nil {
		return 0, err
	}
	if r.ID == 0 {
		id, err := mintRouteID(ctx, s)
		if err != nil {
			return 0, err
		}
		r.ID = id
	}
	ev := s.AuditEvent(audit.CategoryMutation, "route.create", fmt.Sprintf("routes/%d", r.ID), r.Target)
	ev.ParamsSummary = map[string]any{
		"match":  r.Match,
		"target": r.Target,
		"seq":    r.Seq,
	}
	created, err := s.TryWriteAudited(func() ([]objstore.Write, audit.Event, error) {
		w := objstore.Write{
			Op: objstore.Put, Entity: schema.Routes, Key: key, Attrs: routeAttrs(r, "", ""),
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}
		return []objstore.Write{w}, ev, nil
	})
	if err != nil {
		return 0, err
	}
	if created {
		return r.ID, nil
	}
	// The rule is already there and the id it carries is the caller's handle.
	// Nothing was created, so nothing is recorded.
	return routeIDAt(ctx, s, key.Sort)
}

// routeIDAt answers the id the rule at sort already carries, for the two
// writers that get there by having their own create REFUSED: a rule that is
// not there is a contradiction and says so.
func routeIDAt(ctx context.Context, s *store.Store, sort string) (int64, error) {
	id, ok, err := routeAt(ctx, s, sort)
	if err != nil || !ok {
		return 0, fmt.Errorf("route %q refused its own create and is not there", sort)
	}
	return id, nil
}

// routeAt answers the id the rule at one coordinate holds, and whether a rule
// is there at all. The buffered add asks BEFORE it buffers anything: a write
// that has not been sent has no verdict to read back.
func routeAt(ctx context.Context, s *store.Store, sort string) (int64, bool, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Routes, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: sort},
	})
	if err != nil || len(items) == 0 {
		return 0, false, err
	}
	return int64(attrInt(items[0], attrRouteID)), true, nil
}

// PutRouteRow is the audit-free twin of AddRoute, for a caller with no audit
// context of its own.
func PutRouteRow(s *store.Store, r core.Route) (int64, error) {
	if MatchesWebJID(r.Match) {
		return 0, ErrWebJIDRouted
	}
	return putRoute(context.Background(), s, r, "", "")
}

// DeleteRoute removes a rule by id and records it. Returns rows affected (0 is
// not found, and no audit row: a delete that matched nothing is not a
// mutation).
func DeleteRoute(s *store.Store, id int64, v objstore.Version) (int64, error) {
	ctx := context.Background()
	it, r, ok, err := routeByID(ctx, s, id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	ws := &store.WriteSet{}
	ws.Prove(v)
	ws.Add(objstore.Write{Op: objstore.Delete, Entity: schema.Routes, Key: it.Key})
	_, rec := audit.WriteFor(s.AuditEvent(audit.CategoryMutation, "route.delete",
		fmt.Sprintf("routes/%d", id), core.ParseRouteTarget(r.Target).Folder))
	err = s.Apply(ctx, ws, rec)
	if err != nil {
		return 0, err
	}
	return 1, nil
}

// UpdateRoute rewrites a rule by id and records it. Returns rows affected (0
// is not found, and no audit row). An edit that changes seq, target or match
// changes the rule's COORDINATE, so the write is a delete and a put in ONE
// batch; the id is carried across, because it is the handle every agent holds.
func UpdateRoute(s *store.Store, id int64, r core.Route, v objstore.Version) (int64, error) {
	if MatchesWebJID(r.Match) {
		return 0, ErrWebJIDRouted
	}
	ctx := context.Background()
	it, _, ok, err := routeByID(ctx, s, id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, nil
	}
	r.ID = id
	key, err := RouteKey(r)
	if err != nil {
		return 0, err
	}
	writes := []objstore.Write{{
		Op: objstore.Put, Entity: schema.Routes, Key: key, Attrs: routeAttrs(r, "", ""),
	}}
	if key != it.Key {
		// The delete goes FIRST so the two writes name two different items: a
		// batch may name each item once (objstore.ValidateBatch).
		writes = append([]objstore.Write{{
			Op: objstore.Delete, Entity: schema.Routes, Key: it.Key,
		}}, writes...)
	}
	ws := &store.WriteSet{}
	ws.Prove(v)
	ws.Add(writes...)
	ev := s.AuditEvent(audit.CategoryMutation, "route.update", fmt.Sprintf("routes/%d", id), r.Target)
	ev.ParamsSummary = map[string]any{
		"match":  r.Match,
		"target": r.Target,
		"seq":    r.Seq,
	}
	_, rec := audit.WriteFor(ev)
	err = s.Apply(ctx, ws, rec)
	if err != nil {
		return 0, err
	}
	return 1, nil
}

// MatchesWebJID reports whether a route's Match expression includes a chat_jid
// predicate that begins with "web:". Such routes can never fire and silently
// mask the operator's setup error. Exported because routd's resreg face writes
// `routes` itself and must refuse the same rule (BUGS L57).
func MatchesWebJID(match string) bool {
	for f := range strings.FieldsSeq(match) {
		k, pat, ok := strings.Cut(f, "=")
		if !ok || k != "chat_jid" {
			continue
		}
		if strings.HasPrefix(pat, "web:") {
			return true
		}
	}
	return false
}

// routeInSubtree reports whether a route target's folder is folder or below it.
func routeInSubtree(folder, target string) bool {
	return groupfolder.ContainsSep(folder, core.ParseRouteTarget(target).Folder, "/")
}

// ListRoutes returns the rules whose target is inside folder's subtree, or
// every rule for a root caller. The target is the SECOND field of the
// coordinate, so containment is a filter: a folder matches itself, its
// children under "/" and its topics under "#" (groupfolder/README.md).
func ListRoutes(s *store.Store, folder string, isRoot bool) ([]core.Route, error) {
	all, err := allRoutes(context.Background(), s)
	if err != nil || isRoot || folder == "" {
		return all, err
	}
	out := make([]core.Route, 0, len(all))
	for _, r := range all {
		if routeInSubtree(folder, r.Target) {
			out = append(out, r)
		}
	}
	return out, nil
}

// PutRouteInto buffers one rule's creation on the caller's write set and
// answers the id the rule holds, for routd's `/v1/routes` face, where AddRoute
// would record the act twice.
//
// THE RULE IS LOOKED UP BEFORE THE WRITE: an add is idempotent, and a buffered
// write has no verdict to read back. A rule another caller creates between
// that read and the batch REFUSES the guarded create: loud, rather than an id
// no row carries. The id is minted BEFORE anything is buffered (mintRouteID).
func PutRouteInto(ctx context.Context, s *store.Store, ws *store.WriteSet, r core.Route,
	addedBy, addedVia string, refused error) (int64, error) {
	if MatchesWebJID(r.Match) {
		return 0, ErrWebJIDRouted
	}
	key, err := RouteKey(r)
	if err != nil {
		return 0, err
	}
	held, there, err := routeAt(ctx, s, key.Sort)
	if err != nil {
		return 0, err
	}
	if there {
		return held, nil
	}
	if r.ID == 0 {
		id, nerr := mintRouteID(ctx, s)
		if nerr != nil {
			return 0, nerr
		}
		r.ID = id
	}
	if err := ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Put, Entity: schema.Routes, Key: key, Attrs: routeAttrs(r, addedBy, addedVia),
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}); err != nil {
		return 0, err
	}
	return r.ID, nil
}

// DeleteRouteInto buffers the removal of one rule by id and reports whether a
// rule was there to remove. The delete conditions on the item still being
// there, and refused is what a rule another caller removed in between means.
func DeleteRouteInto(ctx context.Context, s *store.Store, ws *store.WriteSet, id int64, refused error) (bool, error) {
	it, _, ok, err := routeByID(ctx, s, id)
	if err != nil || !ok {
		return false, err
	}
	return true, ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Delete, Entity: schema.Routes, Key: it.Key,
		Cond: objstore.Cond{Item: objstore.ItemPresent},
	})
}

// ReplaceFolderRoutesInto buffers the replacement of the rules whose target is
// `folder` or under it with `routes`: routd's set_routes. An empty folder
// replaces the whole table.
//
// EVERY REPLACEMENT RULE IS MINTED A NEW id: set_routes replaces rules, and
// carrying a replaced rule's handle across would hand `delete_route(id)` an
// identity nobody wrote. A replacement whose coordinate an existing rule holds
// is an unconditional Put and that rule is NOT deleted: a batch may name each
// item once. THE WHOLE REPLACEMENT IS ONE BATCH, because a routing table half
// replaced is neither table; past objstore.MaxBatchActions it is REFUSED
// naming the count, a loud answer to an operator who can split the call. The
// largest live instance holds 58 rules (2026-09-07).
func ReplaceFolderRoutesInto(ctx context.Context, s *store.Store, ws *store.WriteSet, folder string,
	routes []core.Route, addedBy, addedVia string) error {
	puts := make([]objstore.Write, 0, len(routes))
	replaced := make(map[string]bool, len(routes))
	// One draw for the whole set: the ids are read off the table once, not once
	// per rule.
	ids, err := MintRouteIDs(ctx, s, len(routes))
	if err != nil {
		return err
	}
	for i, r := range routes {
		if MatchesWebJID(r.Match) {
			return ErrWebJIDRouted
		}
		r.ID = ids[i]
		key, err := RouteKey(r)
		if err != nil {
			return err
		}
		if replaced[key.Sort] {
			return fmt.Errorf("route set carries seq=%d target=%q match=%q twice; "+
				"two rules would address one item", r.Seq, r.Target, r.Match)
		}
		replaced[key.Sort] = true
		puts = append(puts, objstore.Write{
			Op: objstore.Put, Entity: schema.Routes, Key: key, Attrs: routeAttrs(r, addedBy, addedVia),
		})
	}
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Routes, Partition: schema.OwnerRoutd})
	if err != nil {
		return fmt.Errorf("read routes: %w", err)
	}
	writes := make([]objstore.Write, 0, len(items)+len(puts))
	for _, it := range items {
		if replaced[it.Key.Sort] {
			continue
		}
		if folder != "" {
			r, err := RouteFrom(it)
			if err != nil {
				return err
			}
			// The same containment ListRoutes reads with.
			if !routeInSubtree(folder, r.Target) {
				continue
			}
		}
		writes = append(writes, objstore.Write{Op: objstore.Delete, Entity: schema.Routes, Key: it.Key})
	}
	ws.Add(append(writes, puts...)...)
	return nil
}

func DefaultFolderForJID(s *store.Store, jid string) string {
	msg := core.Message{ChatJID: jid, Verb: "message"}
	t := router.ResolveRoute(msg, AllRoutes(s))
	return core.ParseRouteTarget(t).Folder
}

// RoutableToFolder reports whether folder (or a descendant) is the target of any
// route matching jid with the verb predicate ignored.
func RoutableToFolder(s *store.Store, jid, folder string) bool {
	return slices.ContainsFunc(AllRoutes(s), func(r core.Route) bool {
		return router.RouteMatchesIgnoreVerb(r, core.Message{ChatJID: jid}) &&
			groupfolder.Contains(folder, core.ParseRouteTarget(r.Target).Folder)
	})
}
