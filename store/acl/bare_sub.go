package acl

import (
	"context"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const jwtUserPrefix = "user:"

// MigrateBareSubs renames every principal stored under the JWT subject
// (`user:<sub>`) to the bare sub every reader uses: acl rows, memberships and
// the person's profile. A bare twin that already exists keeps its fields, and a
// grant option on either row survives.
func MigrateBareSubs(ctx context.Context, s *store.Store) error {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.ACL, Partition: schema.OwnerRoutd})
	if err != nil {
		return fmt.Errorf("bare subs: read acl: %w", err)
	}
	rows, err := aclRows("bare subs", items)
	if err != nil {
		return err
	}
	bareRows := map[string]core.ACLRow{}
	for _, row := range rows {
		bareRows[aclRowIdentity(row)] = row
	}
	for _, row := range rows {
		bare, ok := strings.CutPrefix(row.Principal, jwtUserPrefix)
		if !ok || bare == "" {
			continue
		}
		old := row
		row.Principal = bare
		if twin, exists := bareRows[aclRowIdentity(row)]; exists && old.GrantOption && !twin.GrantOption {
			twin.GrantOption = true
			if err := RemoveACLRow(s, twin, ""); err != nil {
				return fmt.Errorf("bare subs: replace acl row for %s: %w", bare, err)
			}
			row = twin
		}
		if err := PutACLRow(s, row); err != nil {
			return fmt.Errorf("bare subs: write acl row for %s: %w", bare, err)
		}
		if err := RemoveACLRow(s, old, ""); err != nil {
			return fmt.Errorf("bare subs: drop acl row for %s: %w", old.Principal, err)
		}
	}

	if err := migrateBareMemberships(ctx, s); err != nil {
		return err
	}

	profiles, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.UserProfiles, Partition: schema.OwnerRoutd})
	if err != nil {
		return fmt.Errorf("bare subs: read profiles: %w", err)
	}
	for _, it := range profiles {
		bare, ok := strings.CutPrefix(it.Key.Sort, jwtUserPrefix)
		if !ok || bare == "" {
			continue
		}
		// refused: the bare row already exists, so the old row is deleted below
		if _, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: schema.UserProfiles,
			Key:   objstore.Key{Partition: schema.OwnerRoutd, Sort: bare},
			Attrs: it.Attrs, Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}); err != nil {
			return fmt.Errorf("bare subs: write profile %s: %w", bare, err)
		}
		if err := s.WriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Delete, Entity: schema.UserProfiles, Key: it.Key,
		}); err != nil {
			return fmt.Errorf("bare subs: drop profile %s: %w", it.Key.Sort, err)
		}
	}
	return nil
}

func aclRowIdentity(r core.ACLRow) string {
	return strings.Join([]string{r.Principal, r.Action, r.Scope, r.Params, r.Predicate, r.Effect}, "\x00")
}

func migrateBareMemberships(ctx context.Context, s *store.Store) error {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.ACLMembership, Partition: schema.OwnerRoutd})
	if err != nil {
		return fmt.Errorf("bare subs: read memberships: %w", err)
	}
	for _, it := range items {
		child, parent, err := MembershipEdgeOf(it)
		if err != nil {
			return err
		}
		bareChild, bareParent := strings.TrimPrefix(child, jwtUserPrefix), strings.TrimPrefix(parent, jwtUserPrefix)
		if (bareChild == child && bareParent == parent) || bareChild == "" || bareParent == "" {
			continue
		}
		key, err := MembershipKey(bareChild, bareParent)
		if err != nil {
			return err
		}
		// refused: the bare edge already exists, so the old one is deleted below
		if _, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: schema.ACLMembership, Key: key, Attrs: it.Attrs,
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}); err != nil {
			return fmt.Errorf("bare subs: write membership %s -> %s: %w", bareChild, bareParent, err)
		}
		if err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Delete, Entity: schema.ACLMembership, Key: it.Key}); err != nil {
			return fmt.Errorf("bare subs: drop membership %s -> %s: %w", child, parent, err)
		}
	}
	return nil
}
