package groups

// network.go holds every read and write of `network_rules`: one item per egress
// allowlist entry, addressed by (folder, target).
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd); a second spelling selects
// nothing, silently. The folder leads the coordinate: it is also the purge
// scope, and every one-folder read is a begins_with on `folder + KeySep`.
// `created_at` is core.TS at 30 bytes, the width resreg's entity path stamps
// (BUGS L97).

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/egress/match"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// The attributes a rule item carries. `folder` and `target` are the
// coordinate.
const (
	AttrNetCreatedAt = "created_at"
	AttrNetCreatedBy = "created_by"
)

type NetworkRule struct {
	Folder    string
	Target    string
	CreatedAt time.Time
	CreatedBy string
}

// NetworkRuleKey is the coordinate of one rule. The instance-wide rule spells
// its folder "", a legal coordinate: the separator still divides the parts.
func NetworkRuleKey(folder, target string) (objstore.Key, error) {
	if target == "" {
		return objstore.Key{}, fmt.Errorf("network rule for %q carries no target, "+
			"which is half its coordinate", folder)
	}
	return schema.RoutdKey("network rule", "folder,target", folder, target)
}

// networkRuleFrom reads one item back. A key that does not split into two is a
// LOUD fault: it names a row nobody wrote.
func networkRuleFrom(it objstore.Item) (NetworkRule, error) {
	folder, target, ok := strings.Cut(it.Key.Sort, schema.KeySep)
	if !ok {
		return NetworkRule{}, fmt.Errorf("network rule %q does not split into "+
			"(folder, target)", it.Key.Sort)
	}
	r := NetworkRule{Folder: folder, Target: target, CreatedBy: it.Attrs[AttrNetCreatedBy]}
	if ts := it.Attrs[AttrNetCreatedAt]; ts != "" {
		r.CreatedAt, _ = time.Parse(core.TSLayout, ts)
	}
	return r, nil
}

// networkRulesIn reads the rules of ONE folder, in target order.
func networkRulesIn(ctx context.Context, s *store.Store, folder string) ([]NetworkRule, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.NetworkRules, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.PrefixKey, Value: folder + schema.KeySep},
	})
	if err != nil {
		return nil, fmt.Errorf("read network rules of %q: %w", folder, err)
	}
	return collectNetworkRules(items)
}

func collectNetworkRules(items []objstore.Item) ([]NetworkRule, error) {
	out := make([]NetworkRule, 0, len(items))
	for _, it := range items {
		r, err := networkRuleFrom(it)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// AddNetworkRule validates target where the operator writes it: a rule that
// can never match (a URL, a host:port, an IP) is refused with the reason, not
// stored to read as protection (egress/README.md § Validation). `*` is a folder's allow-all
// marker, the operator CLI's to write; the agent's network_allow rejects it.
// Targets are stored normalized (lowercase, `*.` folded onto its apex), so a
// rule added as *.example.com is removed as example.com. The write is
// create-if-absent: re-adding a rule must not restamp who added it or when.
func AddNetworkRule(s *store.Store, folder, target, by string) error {
	if target != "*" {
		if err := match.ValidEntry(target); err != nil {
			return fmt.Errorf("network rule: %w", err)
		}
		target = match.NormalizeEntry(target)
	}
	key, err := NetworkRuleKey(folder, target)
	if err != nil {
		return err
	}
	attrs := map[string]string{AttrNetCreatedAt: core.NowTS()}
	schema.SetAttr(attrs, AttrNetCreatedBy, by)
	_, err = s.TryWriteAudited(func() ([]objstore.Write, audit.Event, error) {
		// A refusal is the host already being allowed, which is the state the
		// caller asked for.
		w := objstore.Write{
			Op: objstore.Put, Entity: schema.NetworkRules, Key: key, Attrs: attrs,
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}
		ev := s.AuditEvent(audit.CategoryNetwork, "egress.allow.add", "network_rules/"+folder+"/"+target, folder)
		if by != "" {
			ev.Actor, ev.ActorSub = by, by
		}
		ev.ParamsSummary = map[string]any{"target": target}
		return []objstore.Write{w}, ev, nil
	})
	return err
}

// RemoveNetworkRule normalizes target the same way AddNetworkRule stores it,
// so a rule added as *.example.com is removable by the same syntax.
func RemoveNetworkRule(s *store.Store, folder, target string) error {
	if target != "*" {
		target = match.NormalizeEntry(target)
	}
	key, err := NetworkRuleKey(folder, target)
	if err != nil {
		return err
	}
	return s.WriteAudited(func() ([]objstore.Write, audit.Event, error) {
		w := objstore.Write{Op: objstore.Delete, Entity: schema.NetworkRules, Key: key}
		ev := s.AuditEvent(audit.CategoryNetwork, "egress.allow.remove", "network_rules/"+folder+"/"+target, folder)
		ev.ParamsSummary = map[string]any{"target": target}
		return []objstore.Write{w}, ev, nil
	})
}

func ListNetworkRules(s *store.Store, folder string) ([]NetworkRule, error) {
	return networkRulesIn(context.Background(), s, folder)
}

func AllNetworkRules(s *store.Store) ([]NetworkRule, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.NetworkRules, Partition: schema.OwnerRoutd,
	})
	if err != nil {
		return nil, fmt.Errorf("read network rules: %w", err)
	}
	return collectNetworkRules(items)
}

// ResolveAllowlist is every host folder may reach: its own rules and those of
// every ancestor, including the instance-wide "" folder. One read per ancestor
// rather than one of the whole entity; the union is de-duplicated and sorted
// here.
func ResolveAllowlist(s *store.Store, folder string) ([]string, error) {
	ctx := context.Background()
	seen := map[string]bool{}
	for _, f := range folderAncestry(folder) {
		rules, err := networkRulesIn(ctx, s, f)
		if err != nil {
			return nil, err
		}
		for _, r := range rules {
			seen[r.Target] = true
		}
	}
	out := make([]string, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	slices.Sort(out)
	return out, nil
}

func folderAncestry(folder string) []string {
	out := []string{""}
	if folder == "" {
		return out
	}
	parts := strings.Split(folder, "/")
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		out = append(out, cur)
	}
	return out
}

// AddNetworkRuleInto buffers one rule on the caller's write set, for routd's
// agent-facing `network_allow`: the rule rides the batch that carries
// resreg.invoke's single audit_log row. Every attribute is Init and it is a
// Merge rather than a guarded Put, so it has nothing to refuse: allowing a host
// twice is the state the caller asked for, and a refusal would take the audit
// row down with it. It validates and normalizes through the same match grammar
// as AddNetworkRule, so either writer stores the same string.
func AddNetworkRuleInto(s *store.Store, ws *store.WriteSet, folder, target, by string) error {
	if target != "*" {
		if err := match.ValidEntry(target); err != nil {
			return fmt.Errorf("network rule: %w", err)
		}
		target = match.NormalizeEntry(target)
	}
	key, err := NetworkRuleKey(folder, target)
	if err != nil {
		return err
	}
	born := map[string]string{AttrNetCreatedAt: core.NowTS()}
	schema.SetAttr(born, AttrNetCreatedBy, by)
	ws.Add(objstore.Write{
		Op: objstore.Merge, Entity: schema.NetworkRules, Key: key, Init: born,
	})
	return nil
}

// RemoveNetworkRuleInto buffers one rule's removal on the caller's write set. A
// rule that is not there is not an error: closing egress that is already
// closed is the outcome the caller asked for.
func RemoveNetworkRuleInto(s *store.Store, ws *store.WriteSet, folder, target string) error {
	if target != "*" {
		target = match.NormalizeEntry(target)
	}
	key, err := NetworkRuleKey(folder, target)
	if err != nil {
		return err
	}
	ws.Add(objstore.Write{Op: objstore.Delete, Entity: schema.NetworkRules, Key: key})
	return nil
}
