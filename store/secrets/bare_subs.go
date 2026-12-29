package secrets

import (
	"context"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// MigrateBareSubs moves every secret stored under a JWT subject (`user:<sub>`)
// to the bare sub a turn reads. A secret the bare sub already has wins.
func MigrateBareSubs(ctx context.Context, s *store.Store) error {
	items, err := secretsWithPrefix(ctx, s, string(ScopeUser)+schema.KeySep+"user:")
	if err != nil {
		return err
	}
	for _, it := range items {
		parts := strings.Split(it.Key.Sort, schema.KeySep)
		if len(parts) != 3 {
			return fmt.Errorf("secret item %q is not (scope_kind,scope_id,key)", it.Key.Sort)
		}
		key, err := secretKey(ScopeUser, strings.TrimPrefix(parts[1], "user:"), parts[2])
		if err != nil {
			return err
		}
		// refused: the bare sub already has this secret, so the old one is deleted below
		if _, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: schema.Secrets, Key: key, Attrs: it.Attrs,
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}); err != nil {
			return fmt.Errorf("move secret %s: %w", parts[2], err)
		}
		if err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Delete, Entity: schema.Secrets, Key: it.Key}); err != nil {
			return fmt.Errorf("drop moved secret %s: %w", parts[2], err)
		}
	}
	return nil
}
