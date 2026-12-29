package acl

// acl.go holds every read and write of `acl`: one item per grant, addressed by
// the six fields that ARE the grant.
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd); a second spelling selects
// nothing, silently. All six fields are in the coordinate because each changes
// what the row PERMITS. The principal leads, because the evaluator's hot read
// is one begins_with per principal. ListACLByScope and ACLWildcardRows read the
// partition and filter in Go: it is 42 rows on krons, and no index answers a
// substring.
//
// A READ FAILURE IS AN ERROR, NEVER AN EMPTY POLICY (BUGS A4): a partial scan
// could drop a DENY row while keeping the allows above it.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const (
	attrACLGrantedBy   = "granted_by"
	attrACLGrantedAt   = "granted_at"
	attrACLGrantOption = "grant_option"
)

// aclKeyFields is the coordinate, in order, for the error a refusal prints.
const aclKeyFields = "principal,action,scope,params,predicate,effect"

// aclKey is the coordinate of one grant. A value carrying the separator is
// REFUSED: two grants would address one item (resreg/entity.go sortKeyFor
// makes the same refusal). An EMPTY part is allowed, because the separator
// count is fixed.
func aclKey(r core.ACLRow) (objstore.Key, error) {
	if r.Principal == "" || r.Action == "" || r.Scope == "" {
		return objstore.Key{}, fmt.Errorf("acl row carries principal=%q action=%q scope=%q; "+
			"a grant with an empty one of those names nothing", r.Principal, r.Action, r.Scope)
	}
	return schema.RoutdKey("acl row", aclKeyFields, r.Principal, r.Action, r.Scope, r.Params, r.Predicate, r.Effect)
}

func aclRowFrom(it objstore.Item) (core.ACLRow, error) {
	parts := strings.Split(it.Key.Sort, schema.KeySep)
	if len(parts) != 6 {
		return core.ACLRow{}, fmt.Errorf("acl item %q splits into %d parts and its "+
			"coordinate (%s) has 6", it.Key.Sort, len(parts), aclKeyFields)
	}
	return core.ACLRow{
		Principal:   parts[0],
		Action:      parts[1],
		Scope:       parts[2],
		Params:      parts[3],
		Predicate:   parts[4],
		Effect:      parts[5],
		GrantedBy:   it.Attrs[attrACLGrantedBy],
		GrantedAt:   it.Attrs[attrACLGrantedAt],
		GrantOption: it.Attrs[attrACLGrantOption] == "1",
	}, nil
}

// aclAttrs renders the three attributes a grant item carries. `grant_option` is
// ALWAYS written, as "0" or "1": the text resreg's bool encoding renders
// (resreg/codec.go), because both writers must agree byte for byte.
// `granted_at` is core.TS at 30 bytes, for the same reason (BUGS L97).
func aclAttrs(r core.ACLRow) map[string]string {
	attrs := map[string]string{attrACLGrantOption: "0"}
	if r.GrantOption {
		attrs[attrACLGrantOption] = "1"
	}
	schema.SetAttr(attrs, attrACLGrantedBy, r.GrantedBy)
	schema.SetAttr(attrs, attrACLGrantedAt, r.GrantedAt)
	return attrs
}

// The two effect spellings an acl row may carry. ONE declaration: auth reads
// the same pair.
const (
	EffectAllow = "allow"
	EffectDeny  = "deny"
)

// HoldPrefix opens the namespace a hold rule's action lives in: `hold:mcp:reply`
// answers "must a call to `reply` wait for a human?", never "may it run". It is
// here because the seed floor writes these actions; auth reads the same
// constant.
const HoldPrefix = "hold:mcp:"

// ShellEnvPrefix names the grant that puts a folder secret into the agent's
// shell. Here for HoldPrefix's reason; auth aliases it.
const ShellEnvPrefix = "shell:env:"

// EffectAllowed reports whether `effect` is a spelling every evaluator reads.
func EffectAllowed(effect string) bool {
	return effect == EffectAllow || effect == EffectDeny
}

// Capabilities are the actions that shape a folder's sandbox, not a call in it.
var Capabilities = []string{"egress", "web:publish", "gh:write"}

func ACLActionChoices() []string {
	return slices.Concat([]string{"admin", "*", "interact"}, Capabilities,
		[]string{"mcp:*", ShellEnvPrefix + "*", HoldPrefix + "*"})
}

func ValidateACLAction(action string) error {
	if slices.Contains(ACLActionChoices(), action) || strings.Contains(action, ".") {
		return nil
	}
	// A rule namespace takes a whole rule: `hold:send` or `mcp:` is stored and
	// then matches no call.
	for _, ns := range []string{HoldPrefix, ShellEnvPrefix, "mcp:", "ext:"} {
		if rule, ok := strings.CutPrefix(action, ns); ok && rule != "" {
			return nil
		}
	}
	resource, verb, ok := strings.Cut(action, ":")
	if ok && verb != "" && !slices.Contains([]string{"", "hold", "shell", "mcp", "ext"}, resource) {
		return nil
	}
	return fmt.Errorf("unknown action %q — one of %s, mcp:<tool>, "+
		"shell:env:<KEY>, ext:<provider>:<area>:<verb>, hold:mcp:<tool>, "+
		"<resource>:<verb>, <resource>.<verb>",
		action, strings.Join(ACLActionChoices(), ", "))
}

// aclPut renders the create-if-absent write both acl writers issue: a re-grant
// must not restamp who granted a row or clear a grant option it holds.
//
// The effect is validated HERE because every door renders through this
// function: the evaluator reads anything but EffectDeny as a grant, so `denny`
// became an allow (BUGS L272).
func aclPut(r core.ACLRow) (objstore.Write, error) {
	if !EffectAllowed(r.Effect) {
		return objstore.Write{}, fmt.Errorf(
			"acl: effect %q on action %q is not a spelling any evaluator reads; "+
				"use %q or %q", r.Effect, r.Action, EffectAllow, EffectDeny)
	}

	// A predicate on a shell:env: row can only mean "never": ShellEnvKeys
	// (auth/authorize.go) resolves per folder with no Claims, so the key
	// silently stops appearing and nothing logs a denial (BUGS L134).
	if r.Predicate != "" && strings.HasPrefix(r.Action, ShellEnvPrefix) {
		return objstore.Write{}, fmt.Errorf(
			"acl: a predicate on %q can never match — the shell-secret resolver is "+
				"keyed on the folder and carries no claims, so %q would revoke the key "+
				"on every channel rather than narrow it; scope the grant to an exact "+
				"folder instead", r.Action, r.Predicate)
	}
	key, err := aclKey(r)
	if err != nil {
		return objstore.Write{}, err
	}
	if err := ValidateACLAction(r.Action); err != nil {
		return objstore.Write{}, err
	}

	return objstore.Write{
		Op: objstore.Merge, Entity: schema.ACL, Key: key, Init: aclAttrs(r),
	}, nil
}

// ACLGrantWrite is aclPut for the daemons that assemble a folder creation's
// whole batch themselves, with the defaults every other door fills.
func ACLGrantWrite(row core.ACLRow) (objstore.Write, error) { return aclPut(aclDefaults(row)) }

func InviteGrantRow(targetGlob string) core.ACLRow {
	if strings.HasSuffix(targetGlob, "/") {
		targetGlob += "*/**"
	}
	return core.ACLRow{Action: "admin", Scope: targetGlob, Effect: EffectAllow, GrantedBy: "invite"}
}

func WorldGrantRows(owner, folder string) []core.ACLRow {
	return []core.ACLRow{
		{Principal: owner, Action: "admin", Scope: folder + "/**", Effect: EffectAllow, GrantedBy: "onbod"},
		{Principal: FolderPrincipal(folder), Action: "mcp:*", Scope: folder + "/**", Effect: EffectAllow, GrantedBy: "onbod"},
	}
}

// AdminGrantWrite renders the grant that makes `principal` the admin of a
// folder it has just created. The scope is `folder/**`: matchSegments
// (auth/acl.go) ends on `len(in) == 0`, so a bare `eng` covers `eng` and
// REFUSES `eng/sre`, which left a creator unable to administer a child of its
// own folder (BUGS L206). One renderer, so no second shape drifts.
func AdminGrantWrite(principal, folder, grantedBy string) (objstore.Write, error) {
	row := WorldGrantRows(principal, folder)[0]
	row.GrantedBy = grantedBy
	return ACLGrantWrite(row)
}

func aclDefaults(r core.ACLRow) core.ACLRow {
	if r.Effect == "" {
		r.Effect = EffectAllow
	}
	if r.GrantedAt == "" {
		r.GrantedAt = core.NowTS()
	}
	return r
}

// GrantDefaults applies the defaults a GRANT WRITER fills in: action `admin`,
// effect `allow`. routd's acl resource and `arizuko group grant`/`ungrant`
// share it, so the revoke addresses the coordinate the grant wrote (BUGS L138)
// and auth.Delegate judges the row the write produces (BUGS L93).
//
// It is NOT aclDefaults: that one fills no action, and merging them would
// default it to `admin` for three callers, which is a decision (BUGS L345).
func GrantDefaults(row core.ACLRow) core.ACLRow {
	if row.Action == "" {
		row.Action = "admin"
	}
	if row.Effect == "" {
		row.Effect = EffectAllow
	}
	return row
}

// OperatorShape identifies the raw operator membership shortcut.
func OperatorShape(row core.ACLRow) bool {
	return row.Scope == "**" && row.Action == "" && (row.Effect == "" || row.Effect == EffectAllow) && row.Params == "" && row.Predicate == ""
}

// AddACLRow grants a row idempotently and records it.
func AddACLRow(s *store.Store, row core.ACLRow, v objstore.Version) error {
	row = aclDefaults(row)
	w, err := aclPut(row)
	if err != nil {
		return err
	}
	// A refusal is the grant already being there, and it records nothing.
	ev := s.AuditEvent(audit.CategoryAuthZ, "acl.add",
		fmt.Sprintf("acl/%s/%s/%s", row.Principal, row.Action, row.Scope), row.Scope)
	if ev.ActorSub == "" && row.GrantedBy != "" {
		ev.Actor, ev.ActorSub = row.GrantedBy, row.GrantedBy
	}
	ev.ParamsSummary = map[string]any{
		"principal":  row.Principal,
		"action":     row.Action,
		"scope":      row.Scope,
		"effect":     row.Effect,
		"predicate":  row.Predicate,
		"granted_by": row.GrantedBy,
	}
	_, rec := audit.WriteFor(ev)
	ws := &store.WriteSet{}
	ws.Add(w)
	ws.Prove(v)
	return s.Apply(context.Background(), ws, rec)
}

func RemoveACLRow(s *store.Store, row core.ACLRow, v objstore.Version) error {
	if row.Effect == "" {
		row.Effect = EffectAllow
	}
	key, err := aclKey(row)
	if err != nil {
		return err
	}
	ev := s.AuditEvent(audit.CategoryAuthZ, "acl.remove",
		fmt.Sprintf("acl/%s/%s/%s", row.Principal, row.Action, row.Scope), row.Scope)
	ev.ParamsSummary = map[string]any{
		"principal": row.Principal,
		"action":    row.Action,
		"scope":     row.Scope,
		"effect":    row.Effect,
	}
	_, rec := audit.WriteFor(ev)
	ws := &store.WriteSet{}
	ws.Add(objstore.Write{Op: objstore.Delete, Entity: schema.ACL, Key: key})
	ws.Prove(v)
	return s.Apply(context.Background(), ws, rec)
}

// PutACLRow is the audit-free twin of AddACLRow, for a caller with no audit
// context of its own.
func PutACLRow(s *store.Store, row core.ACLRow) error {
	w, err := aclPut(aclDefaults(row))
	if err != nil {
		return err
	}
	// A refusal is the grant already being there (aclPut).
	_, err = s.TryWriteEntities(context.Background(), nil, w)
	return err
}

func aclItems(s *store.Store, who string, q objstore.Query) ([]core.ACLRow, error) {
	items, err := s.Obj().Query(context.Background(), q)
	if err != nil {
		return nil, fmt.Errorf("acl: %s: %w", who, err)
	}
	return aclRows(who, items)
}

func aclRows(who string, items []objstore.Item) ([]core.ACLRow, error) {
	out := make([]core.ACLRow, 0, len(items))
	for _, it := range items {
		r, err := aclRowFrom(it)
		if err != nil {
			return nil, fmt.Errorf("acl: %s: %w", who, err)
		}
		out = append(out, r)
	}
	return out, nil
}

func aclAll(s *store.Store, who string) ([]core.ACLRow, error) {
	return aclItems(s, who, objstore.Query{Entity: schema.ACL, Partition: schema.OwnerRoutd})
}

// ACLRowsFor returns rows whose principal EXACTLY matches any element of
// principals; wildcard-bearing principals come from ACLWildcardRows. One
// begins_with per principal, and the separator ends it, so `folder:a` cannot
// reach `folder:ab`.
func ACLRowsFor(s *store.Store, principals []string) ([]core.ACLRow, error) {
	if len(principals) == 0 {
		return nil, nil
	}
	var out []core.ACLRow
	for _, p := range principals {
		rows, err := aclItems(s, "read rows for principals", objstore.Query{
			Entity: schema.ACL, Partition: schema.OwnerRoutd,
			Key: objstore.KeyPredicate{Op: objstore.PrefixKey, Value: p + schema.KeySep},
		})
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}

	aclOrder(out)
	return out, nil
}

// ListACL returns every acl row, optionally filtered by principal.
func ListACL(s *store.Store, principal string) ([]core.ACLRow, error) {
	if principal != "" {
		return ACLRowsFor(s, []string{principal})
	}
	return aclAll(s, "list rows")
}

// ACLWildcardRows returns rows whose stored principal contains a glob segment
// (`*`); Authorize evaluates them as a second pass against the expanded
// principal set.
func ACLWildcardRows(s *store.Store) ([]core.ACLRow, error) {
	items, err := objstore.IndexItems(context.Background(), s.Obj(), "acl/wildcard", objstore.KeyPredicate{}, 0)
	if err != nil {
		return nil, fmt.Errorf("acl: read wildcard rows: %w", err)
	}
	return aclRows("read wildcard rows", items)
}

func aclOrder(rows []core.ACLRow) {
	slices.SortFunc(rows, func(a, b core.ACLRow) int {
		return strings.Compare(
			strings.Join([]string{a.Principal, a.Action, a.Scope, a.Params, a.Predicate, a.Effect}, schema.KeySep),
			strings.Join([]string{b.Principal, b.Action, b.Scope, b.Params, b.Predicate, b.Effect}, schema.KeySep))
	})
}

// PutACLRowInto buffers a grant on the caller's write set, for routd's
// `/v1/acl` face: the grant rides the batch that carries resreg.invoke's one
// audit_log row, and AddACLRow would record the act twice. aclPut is a Merge,
// so it REFUSES NOTHING and can ride beside a write whose refusal is an answer.
func PutACLRowInto(s *store.Store, ws *store.WriteSet, row core.ACLRow) error {
	w, err := aclPut(aclDefaults(row))
	if err != nil {
		return err
	}
	ws.Add(w)
	return nil
}

// RemoveACLRowInto buffers the revocation of ONE row on the caller's write set,
// with the error its refusal means: a revoke that did nothing must never read
// as success. All six coordinate fields address the row; a revoke that matched
// on fewer removed a wider grant than the caller named (BUGS L79).
func RemoveACLRowInto(s *store.Store, ws *store.WriteSet, row core.ACLRow, refused error) error {
	key, err := aclKey(aclDefaults(row))
	if err != nil {
		return err
	}
	return ws.AddGuarded(refused, objstore.Write{
		Op: objstore.Delete, Entity: schema.ACL, Key: key,
		Cond: objstore.Cond{Item: objstore.ItemPresent},
	})
}

// MigrateACLWildcard indexes the wildcard ACL rows once, and refuses to mark
// itself done while a row's coordinate does not parse. routd runs it after
// MigrateStateIndexes.
func MigrateACLWildcard(ctx context.Context, s *store.Store) error {
	marker := objstore.Key{Partition: "migrations", Sort: schema.ACLWildcardMigration}
	if _, done, err := s.ItemAt(ctx, objstore.IndexEntity, marker); err != nil || done {
		return err
	}
	q := objstore.Query{Entity: schema.ACL, Partition: schema.OwnerRoutd}
	items, err := s.Obj().Query(ctx, q)
	if err != nil {
		return err
	}
	if _, err := aclRows("validate wildcard migration", items); err != nil {
		return err
	}
	return objstore.Reindex(ctx, s.Obj(), marker.Sort, []objstore.Query{q})
}
