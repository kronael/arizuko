package acl

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const jwtUserPrefix = "user:"

// onbodGrantors are the GrantedBy values of the rows an older onbod wrote under
// the JWT subject: a world owner's (WorldGrantRows) and an invitee's
// (InviteGrantRow). Any other `user:` row belongs to someone else, and routd's
// REST authorizes with the prefixed subject, so it is left alone.
var onbodGrantors = []string{"onbod", "invite"}

// MigrateBareSubs renames what an older onbod wrote under the JWT subject
// (`user:<sub>`) to the bare sub every other reader uses: the acl rows a world
// or invite granted to the person and the person's profile. A bare twin that already exists keeps its fields, and a grant option on
// either row survives.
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
		if !ok || bare == "" || !slices.Contains(onbodGrantors, row.GrantedBy) {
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
