package acl

import (
	"context"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const jwtUserPrefix = "user:"

// MigrateBareSubs renames what onbod wrote under the JWT subject (`user:<sub>`)
// to the bare sub every other reader uses: the acl rows a world or invite
// granted to the person and the person's profile. It is idempotent: a key that
// is already bare is untouched, and a bare item that exists wins over its
// prefixed twin, which is then dropped.
func MigrateBareSubs(ctx context.Context, s *store.Store) error {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.ACL, Partition: schema.OwnerRoutd})
	if err != nil {
		return fmt.Errorf("bare subs: read acl: %w", err)
	}
	rows, err := aclRows("bare subs", items)
	if err != nil {
		return err
	}
	for _, row := range rows {
		bare, ok := strings.CutPrefix(row.Principal, jwtUserPrefix)
		if !ok || bare == "" {
			continue
		}
		old := row
		row.Principal = bare
		if err := PutACLRow(s, row); err != nil {
			return fmt.Errorf("bare subs: write acl row for %s: %w", bare, err)
		}
		if err := RemoveACLRow(s, old, ""); err != nil {
			return fmt.Errorf("bare subs: drop acl row for %s: %w", old.Principal, err)
		}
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
