package acl

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const jwtUserPrefix = "user:"

// MigrateBareSubs renames every principal stored under the JWT subject
// (`user:<sub>`) to the bare sub every reader uses: acl rows, memberships and
// the person's profile. A bare twin that already exists keeps its fields, and a
// grant option on either row survives. routd runs it before it serves.
func MigrateBareSubs(ctx context.Context, s *store.Store) error {
	if err := migrateBareRows(ctx, s); err != nil {
		return err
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

// migrateBareRows moves each item as it is stored, so a row with an action the
// writers refuse today still moves.
func migrateBareRows(ctx context.Context, s *store.Store) error {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.ACL, Partition: schema.OwnerRoutd})
	if err != nil {
		return fmt.Errorf("bare subs: read acl: %w", err)
	}
	for _, it := range items {
		principal, rest, _ := strings.Cut(it.Key.Sort, schema.KeySep)
		bare, ok := strings.CutPrefix(principal, jwtUserPrefix)
		if !ok || bare == "" {
			continue
		}
		if strings.HasPrefix(bare, "*") {
			// `user:**` meant every person; `**` would mean every agent too
			slog.Error("acl row matches nobody: it names every signed-in person as user:*; write one row per login provider, such as google:*",
				"row", strings.ReplaceAll(it.Key.Sort, schema.KeySep, " "))
			continue
		}
		key := objstore.Key{Partition: it.Key.Partition, Sort: bare + schema.KeySep + rest}
		moved, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: schema.ACL, Key: key, Attrs: it.Attrs,
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		})
		if err != nil {
			return fmt.Errorf("bare subs: write acl row for %s: %w", bare, err)
		}
		if !moved && it.Attrs[attrACLGrantOption] == "1" {
			if err := s.WriteEntities(ctx, nil, objstore.Write{
				Op: objstore.Update, Entity: schema.ACL, Key: key,
				Attrs: map[string]string{attrACLGrantOption: "1"},
			}); err != nil {
				return fmt.Errorf("bare subs: keep the grant option of %s: %w", bare, err)
			}
		}
		if err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Delete, Entity: schema.ACL, Key: it.Key}); err != nil {
			return fmt.Errorf("bare subs: drop acl row for %s: %w", principal, err)
		}
	}
	return nil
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
		if bareChild != bareParent {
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
		}
		if err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Delete, Entity: schema.ACLMembership, Key: it.Key}); err != nil {
			return fmt.Errorf("bare subs: drop membership %s -> %s: %w", child, parent, err)
		}
	}
	return nil
}
