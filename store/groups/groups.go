package groups

// groups.go holds every read and write of `groups`: one item per group,
// addressed by its folder.
//
// The partition is OwnerRoutd because resreg's entity path writes these items
// too (resreg.SubsystemRoutd IS schema.OwnerRoutd). The folder is the
// coordinate, so a subtree is one begins_with (`objstore.PrefixKey` with the
// separator): an exact, case-sensitive prefix with no wildcard characters.
//
// Two JSON documents live in attributes: `container_config` is
// core.Group.Config (the spawn shape), and `config` is the operator SETTINGS
// (model, open, the two observe windows). Only the settings'
// own writers touch the second, which is what makes an upsert of the first
// safe.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
)

// The attributes a group item carries. `folder` is NOT among them: it is the
// coordinate.
const (
	attrGrpAddedAt         = "added_at"
	attrGrpContainerConfig = "container_config"
	attrGrpProduct         = "product"
	attrGrpConfig          = "config"
	attrGrpUpdatedAt       = "updated_at"
	attrGrpCostCap         = "cost_cap_cents_per_day"
)

// The keys inside the settings document: the operator-facing names
// `arizuko group set` and the dashboard write.
const (
	cfgOpen           = "open"
	cfgObserveWinMsgs = "observe_window_messages"
	cfgObserveWinChar = "observe_window_chars"
)

// GroupKey is the coordinate of one group.
func GroupKey(folder string) (objstore.Key, error) {
	if folder == "" {
		return objstore.Key{}, errors.New("group row carries no folder, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerRoutd, Sort: folder}, nil
}

func decodeSettings(it objstore.Item) (map[string]any, error) {
	out := map[string]any{}
	if raw := it.Attrs[attrGrpConfig]; raw != "" {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &fields); err != nil || fields == nil {
			return nil, fmt.Errorf("group %q invalid settings JSON", it.Key.Sort)
		}
		for key, value := range fields {
			if key == "harness" || key == "agent" {
				out[key] = value
				continue
			}
			var decoded any
			if err := json.Unmarshal(value, &decoded); err != nil {
				return nil, fmt.Errorf("group %q invalid settings JSON", it.Key.Sort)
			}
			out[key] = decoded
		}
	}
	return out, nil
}

func GroupConfig(s *store.Store, folder string) (json.RawMessage, json.RawMessage, []core.Mount, error) {
	it, ok, err := groupItem(context.Background(), s, folder)
	if err != nil || !ok {
		return nil, nil, nil, err
	}
	var cfg core.GroupConfig
	if raw := it.Attrs[attrGrpContainerConfig]; raw != "" && raw != "{}" {
		if json.Unmarshal([]byte(raw), &cfg) != nil {
			cfg = core.GroupConfig{}
		}
	}
	raw := it.Attrs[attrGrpConfig]
	if raw == "" {
		return nil, nil, cfg.Mounts, nil
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &settings); err != nil || settings == nil {
		return nil, nil, nil, fmt.Errorf("group %q invalid settings JSON", folder)
	}
	return settings["harness"], settings["agent"], cfg.Mounts, nil
}

var agentName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// ParseGroupAgent reads a group's `agent` setting: the name of the command that
// guest init runs from /usr/local/bin for each turn. "" is ant.
func ParseGroupAgent(value json.RawMessage) (string, error) {
	if len(value) == 0 {
		return "", nil
	}
	var name string
	if json.Unmarshal(value, &name) != nil || !agentName.MatchString(name) {
		return "", fmt.Errorf("invalid group agent: %s", value)
	}
	return name, nil
}

// settingNum reads one numeric setting. A key holding JSON null is the same
// answer as a missing key, which is what SetGroupObserveWindow writes to clear.
func settingNum(cfg map[string]any, key string) (int, bool) {
	v, ok := cfg[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case bool:
		if n {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// groupFrom builds one group from one item.
func groupFrom(it objstore.Item) (core.Group, error) {
	g := core.Group{Folder: it.Key.Sort, Product: it.Attrs[attrGrpProduct]}
	g.AddedAt, _ = time.Parse(core.TSLayout, it.Attrs[attrGrpAddedAt])
	if raw := it.Attrs[attrGrpContainerConfig]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &g.Config); err != nil {
			// A zero Config is the default container config, so the group would run
			// on defaults while the row says otherwise.
			slog.Warn("group container config will not parse; the group runs on defaults",
				"folder", it.Key.Sort, "err", err)
		}
	}
	cfg, err := decodeSettings(it)
	if agent, ok := cfg["agent"].(json.RawMessage); ok {
		g.Agent, err = ParseGroupAgent(agent)
		if err != nil {
			err = fmt.Errorf("group %q: %w", it.Key.Sort, err)
		}
	}
	if harness, ok := cfg["harness"].(json.RawMessage); ok {
		g.Harness = harness
	}
	// Defaults match GroupObserveWindow: absent `open`
	// means OPEN, and an unset window is -1, not 0 (a cap of nothing).
	open, ok := settingNum(cfg, cfgOpen)
	g.Open = !ok || open != 0
	g.ObserveWindowMessages, g.ObserveWindowChars = -1, -1
	if n, ok := settingNum(cfg, cfgObserveWinMsgs); ok {
		g.ObserveWindowMessages = n
	}
	if n, ok := settingNum(cfg, cfgObserveWinChar); ok {
		g.ObserveWindowChars = n
	}
	return g, err
}

// groupItem reads one group's item by its folder.
func groupItem(ctx context.Context, s *store.Store, folder string) (objstore.Item, bool, error) {
	key, err := GroupKey(folder)
	if err != nil {
		return objstore.Item{}, false, err
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Groups, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		return objstore.Item{}, false, fmt.Errorf("read group %q: %w", folder, err)
	}
	if len(items) == 0 {
		return objstore.Item{}, false, nil
	}
	return items[0], true, nil
}

// groupAttrs renders the fields an upsert owns.
func groupAttrs(g core.Group) (map[string]string, error) {
	cfgJSON, err := json.Marshal(g.Config)
	if err != nil {
		return nil, fmt.Errorf("group %q container config: %w", g.Folder, err)
	}
	product := g.Product
	if product == "" {
		product = core.DefaultProduct
	}
	attrs := map[string]string{
		attrGrpContainerConfig: string(cfgJSON),
		attrGrpProduct:         product,
		attrGrpUpdatedAt:       core.NowTS(),
	}
	return attrs, nil
}

// GroupCreateWrite hands the groups CREATE to the daemons that assemble a
// folder creation's whole batch themselves (dashd, onbod): the row, the member
// edge and an admin grant land together (BUGS L119). It is create-if-absent
// and the ONLY guarded write in either batch, so a refused batch is the folder
// ALREADY BEING THERE; PutGroupRow is an upsert and would hand it over silently.
func GroupCreateWrite(g core.Group) (objstore.Write, error) {
	key, err := GroupKey(g.Folder)
	if err != nil {
		return objstore.Write{}, err
	}
	attrs, err := groupAttrs(g)
	if err != nil {
		return objstore.Write{}, err
	}
	attrs[attrGrpAddedAt] = core.TS(g.AddedAt)
	return objstore.Write{
		Op: objstore.Put, Entity: schema.Groups, Key: key, Attrs: attrs,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}, nil
}

// groupUpsert renders the ONE write an upsert is. `added_at` is Init because it
// is the instant the folder APPEARED, and every caller but the CLI's
// `group add` passes time.Now().
func groupUpsert(g core.Group) (objstore.Write, error) {
	key, err := GroupKey(g.Folder)
	if err != nil {
		return objstore.Write{}, err
	}
	attrs, err := groupAttrs(g)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Merge, Entity: schema.Groups, Key: key, Attrs: attrs,
		Init: map[string]string{attrGrpAddedAt: core.TS(g.AddedAt)},
	}, nil
}

// PutGroupRow upserts one groups row and writes no audit row: each caller
// records its own act. A groups row implies the member edge, in the SAME batch
// (BUGS L119): a folder with no edge expands to nothing and comes up with no
// messaging tools at all.
func PutGroupRow(s *store.Store, g core.Group) error {
	ctx := context.Background()
	row, err := groupUpsert(g)
	if err != nil {
		return err
	}
	// The upsert is a Merge and the edge is create-if-absent, so nothing in
	// this batch can refuse and the verdict says only that it ran.
	if _, err := acl.SeedMemberRole(ctx, s, g.Folder, "", row); err != nil {
		return err
	}
	return nil
}

// DeleteGroupRow removes the one groups row and nothing else: no subtree, no
// acl row, no edge. It undoes a row the caller itself just wrote, so a deny an
// operator placed under the folder before it existed stays (BUGS L669). A
// folder that is not there is not an error.
func DeleteGroupRow(s *store.Store, folder string) error {
	key, err := GroupKey(folder)
	if err != nil {
		return err
	}
	return s.WriteEntities(context.Background(), nil,
		objstore.Write{Op: objstore.Delete, Entity: schema.Groups, Key: key})
}

// DeleteCreatedGroup undoes what one create wrote and nothing else: the groups
// row, its default tasks and its member edge, in one batch. A groups row implies
// the edge (BUGS L119), so a row taken away takes the edge it was born with. No
// subtree and no acl row go with it, so a deny an operator placed under the
// folder before it existed stays (BUGS L669). A write that is not there is not
// an error.
func DeleteCreatedGroup(s *store.Store, folder string) error {
	key, err := GroupKey(folder)
	if err != nil {
		return err
	}
	edge, err := acl.MembershipKey(acl.FolderPrincipal(folder), acl.RoleMember)
	if err != nil {
		return err
	}
	seeded, err := tasks.DefaultTaskWrites(folder, folder)
	if err != nil {
		return err
	}
	writes := []objstore.Write{
		{Op: objstore.Delete, Entity: schema.Groups, Key: key},
		{Op: objstore.Delete, Entity: schema.ACLMembership, Key: edge},
	}
	for _, w := range seeded {
		writes = append(writes, objstore.Write{Op: objstore.Delete, Entity: w.Entity, Key: w.Key})
	}
	return s.WriteEntities(context.Background(), nil, writes...)
}

// GroupFolders lists every group's folder in path order, capped at limit (0 is
// uncapped). It answers with an ERROR where AllGroups answers with a nil map:
// dashd's portal dot must not print 0 for a store it could not reach, and
// onbod's world picker must not offer an empty list it merely failed to read.
func GroupFolders(s *store.Store, limit int) ([]string, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Groups, Partition: schema.OwnerRoutd, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read group folders: %w", err)
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Key.Sort)
	}
	return out, nil
}

func AllGroups(s *store.Store) map[string]core.Group {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Groups, Partition: schema.OwnerRoutd,
	})
	if err != nil {
		slog.Error("AllGroups read failed; failing closed", "err", err)
		return nil
	}
	out := make(map[string]core.Group, len(items))
	for _, it := range items {
		g, _ := groupFrom(it)
		out[g.Folder] = g
	}
	return out
}

func GroupByFolder(s *store.Store, folder string) (core.Group, bool) {
	g, ok, _ := GroupByFolderChecked(s, folder)
	return g, ok
}

func GroupByFolderChecked(s *store.Store, folder string) (core.Group, bool, error) {
	it, ok, err := groupItem(context.Background(), s, folder)
	if err != nil || !ok {
		return core.Group{}, ok, err
	}
	g, err := groupFrom(it)
	return g, true, err
}

// SetGroupOpen flips the visibility bit. The group must exist.
func SetGroupOpen(s *store.Store, folder string, open bool) error {
	ctx := context.Background()
	it, ok, err := groupItem(ctx, s, folder)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("group %q has no row to set %s on", folder, cfgOpen)
	}
	cfg, err := decodeSettings(it)
	if err != nil {
		return err
	}
	cfg[cfgOpen] = store.Btoi(open)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("group %q settings: %w", folder, err)
	}
	err = s.WriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Groups, Key: it.Key,
		Attrs: map[string]string{attrGrpConfig: string(raw)},
		Cond:  objstore.Cond{Where: []objstore.Cmp{tasks.AttrIs(attrGrpConfig, it.Attrs[attrGrpConfig])}},
	})
	return err
}

// GroupObserveWindow returns the per-group observe-window caps. (-1,-1) means
// "not set; fall back to env defaults". Per-route caps win over per-group,
// per-group over env. A store failure or a settings document that does not
// parse is an error, never "not set". ROUTING.md.
func GroupObserveWindow(s *store.Store, folder string) (msgs, chars int, err error) {
	msgs, chars = -1, -1
	it, ok, err := groupItem(context.Background(), s, folder)
	if err != nil || !ok {
		return msgs, chars, err
	}
	cfg, err := decodeSettings(it)
	if err != nil {
		return msgs, chars, err
	}
	if n, set := settingNum(cfg, cfgObserveWinMsgs); set {
		msgs = n
	}
	if n, set := settingNum(cfg, cfgObserveWinChar); set {
		chars = n
	}
	return msgs, chars, nil
}

// SetGroupObserveWindow writes per-group caps; pass -1 to clear a field, which
// is stored as JSON null.
func SetGroupObserveWindow(s *store.Store, folder string, msgs, chars int) error {
	ctx := context.Background()
	it, ok, err := groupItem(ctx, s, folder)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("group %q has no row to set an observe window on", folder)
	}
	cfg, err := decodeSettings(it)
	if err != nil {
		return err
	}
	cfg[cfgObserveWinMsgs] = nil
	if msgs >= 0 {
		cfg[cfgObserveWinMsgs] = msgs
	}
	cfg[cfgObserveWinChar] = nil
	if chars >= 0 {
		cfg[cfgObserveWinChar] = chars
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("group %q settings: %w", folder, err)
	}
	err = s.WriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Groups, Key: it.Key,
		Attrs: map[string]string{attrGrpConfig: string(raw)},
		Cond:  objstore.Cond{Where: []objstore.Cmp{tasks.AttrIs(attrGrpConfig, it.Attrs[attrGrpConfig])}},
	})
	return err
}

// SetGroupSettings writes the requested group settings in one audited mutation.
func SetGroupSettings(s *store.Store, folder string, settings map[string]json.RawMessage) error {
	if value, ok := settings["agent"]; ok {
		if len(value) == 0 {
			return errors.New("agent value required")
		}
		if _, err := ParseGroupAgent(value); err != nil {
			return err
		}
	}
	if value, ok := settings["harness"]; ok && value != nil {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(value, &object); err != nil || object == nil {
			return errors.New("harness must be a JSON object")
		}
	}
	if len(settings) == 0 {
		return nil
	}
	return s.WriteAudited(func() ([]objstore.Write, audit.Event, error) {
		it, ok, err := groupItem(context.Background(), s, folder)
		if err != nil {
			return nil, audit.Event{}, err
		}
		if !ok {
			return nil, audit.Event{}, fmt.Errorf("group %q not found", folder)
		}
		cfg := map[string]json.RawMessage{}
		if raw := it.Attrs[attrGrpConfig]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil || cfg == nil {
				return nil, audit.Event{}, fmt.Errorf("group %q invalid settings JSON", folder)
			}
		}
		for key, value := range settings {
			if key == "harness" && value == nil {
				delete(cfg, key)
			} else {
				cfg[key] = value
			}
		}
		raw, err := json.Marshal(cfg)
		if err != nil {
			return nil, audit.Event{}, err
		}
		return []objstore.Write{{Op: objstore.Update, Entity: schema.Groups, Key: it.Key,
			Attrs: map[string]string{attrGrpConfig: string(raw)},
			Cond:  objstore.Cond{Where: []objstore.Cmp{tasks.AttrIs(attrGrpConfig, it.Attrs[attrGrpConfig])}},
		}}, s.AuditEvent(audit.CategoryMutation, "group.settings", "groups/"+folder, folder), nil
	})
}

// costCapOf reads the per-group daily spend cap, in cents. Absent is no cap.
func costCapOf(it objstore.Item) int {
	n, err := strconv.Atoi(it.Attrs[attrGrpCostCap])
	if err != nil {
		return 0
	}
	return n
}

// FolderCap returns the folder's per-day spend cap in cents. Zero means
// uncapped, also for an unknown group: inventing a cap would stop turns nobody
// capped.
func FolderCap(s *store.Store, folder string) (int, error) {
	it, ok, err := groupItem(context.Background(), s, folder)
	if err != nil || !ok {
		return 0, err
	}
	return costCapOf(it), nil
}

// SetFolderCap writes the folder's per-day spend cap. Zero is WRITTEN as "0"
// rather than taken away: the exception to "absent is the only null", because
// resreg's writer of these items renders every int field always
// (resreg/entity.go itemFor) and the two writers must agree byte for byte. A
// missing group is an ERROR: `arizuko budget set` must not print success over
// a cap that was never stored.
func SetFolderCap(s *store.Store, folder string, cents int) error {
	key, err := GroupKey(folder)
	if err != nil {
		return err
	}
	err = s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Groups, Key: key,
		Attrs: map[string]string{attrGrpCostCap: strconv.Itoa(cents)},
	})
	return err
}
