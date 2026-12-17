package main

import (
	"context"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/resreg"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/invites"
	"github.com/kronael/arizuko/store/onboarding"
	"github.com/kronael/arizuko/store/schema"
)

func openOwned() (*store.Store, error) {
	d, closeStore, err := store.OwnerDriver(schema.OwnerOnbod)
	if err != nil {
		return nil, err
	}
	if err := prepareOwned(d); err != nil {
		closeStore() //nolint:errcheck // the open already failed
		return nil, err
	}
	s := store.NewOver(d)
	if err := onboarding.MigrateOnboardingIndexes(context.Background(), s); err != nil {
		closeStore() //nolint:errcheck // the migration already failed
		return nil, err
	}
	return s, nil
}

func prepareOwned(d store.Driver) error {
	ctx := context.Background()
	if err := store.PrepareOwner(ctx, d, schema.OwnerOnbod); err != nil {
		return err
	}
	return resreg.EnsureSubsystem(ctx, d, d, resreg.SubsystemOnbod)
}

// bareSubsMarker records that the rename below ran.
var bareSubsMarker = objstore.Key{Partition: "migrations", Sort: "bare-subs-v1"}

// migrateBareSubs renames what an older onbod wrote under the JWT subject
// (`user:<sub>`) to the bare sub it now reads. It runs once: the marker is on
// onbod's own store.
func migrateBareSubs(ctx context.Context, routd, onbod *store.Store) error {
	if _, done, err := onbod.ItemAt(ctx, objstore.IndexEntity, bareSubsMarker); err != nil || done {
		return err
	}
	if err := acl.MigrateBareSubs(ctx, routd); err != nil {
		return err
	}
	if err := invites.MigrateBareRedemptions(ctx, onbod); err != nil {
		return err
	}
	_, err := onbod.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Put, Entity: objstore.IndexEntity, Key: bareSubsMarker,
		Attrs: map[string]string{"done": "1"}, Cond: objstore.Cond{Item: objstore.ItemAbsent},
	})
	return err
}
