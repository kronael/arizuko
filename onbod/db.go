package main

import (
	"context"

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

// migrateBareSubs renames what an older onbod wrote under the JWT subject
// (`user:<sub>`) to the bare sub it now reads. It runs at every start: it
// moves only rows onbod and invites granted, and it finds nothing once they are
// renamed, so a restore of a pre-upgrade dump is healed by the next start.
func migrateBareSubs(ctx context.Context, routd, onbod *store.Store) error {
	if err := acl.MigrateBareSubs(ctx, routd); err != nil {
		return err
	}
	return invites.MigrateBareRedemptions(ctx, onbod)
}
