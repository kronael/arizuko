package store

import (
	"context"
	"fmt"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

// The counters this package mints, and the attribute each is held in.
const (
	// CounterRouteID is the largest route id handed out.
	CounterRouteID = "routes.id"
	// counterAttr holds the count.
	counterAttr = "n"
)

// Driver is what preparing this package's entities takes. CreateEntity is not
// on objstore.Store because schema is driver-local and an engine with no DDL
// implements it as a no-op (store/README.md).
type Driver interface {
	objstore.Store
	CreateEntity(ctx context.Context, entity string) error
}

// EnsureEntitySet prepares exactly the entities NAMED, plus the owner's counters
// and version marker. It takes a set rather than an owner because CreateEntity
// PROBES the columns it needs: a caller that asked for a whole owner's set
// would fail on an entity it does not hold. PrepareOwner is the owner-shaped
// door built on it.
func EnsureEntitySet(ctx context.Context, d Driver, owner string, entities ...string) error {
	for _, entity := range entities {
		if err := d.CreateEntity(ctx, entity); err != nil {
			return err
		}
	}
	if err := ensureCounters(ctx, d, owner); err != nil {
		return err
	}
	return ensureScopes(ctx, d, owner)
}

// countersByOwner names the counters each owner mints. A counter has to EXIST
// before the first increment: objstore.Increment refuses a missing item.
var countersByOwner = map[string][]string{schema.OwnerRoutd: {CounterRouteID}}

// ensureCounters seeds each of one owner's counters at zero, once. An existing
// counter is left alone, so a value a migration carried over survives.
func ensureCounters(ctx context.Context, d Driver, owner string) error {
	names := countersByOwner[owner]
	if len(names) == 0 {
		return nil
	}
	// A caller naming a SUBSET of the owner's entities has no reason to name
	// this one, and the seed below writes into it.
	if err := d.CreateEntity(ctx, schema.Counters); err != nil {
		return err
	}
	for _, name := range names {
		err := PutIfAbsent(ctx, d, objstore.Write{
			Op:     objstore.Put,
			Entity: schema.Counters,
			Key:    objstore.Key{Partition: owner, Sort: name},
			Attrs:  map[string]string{counterAttr: "0"},
		})
		if err != nil {
			return fmt.Errorf("seed counter %s/%s: %w", owner, name, err)
		}
	}
	return nil
}

// NextNumber hands out the next value of one counter, or fails. It is the
// AUTOINCREMENT of a single imperative write; the apply path mints from the
// whole row set instead (resreg/entity.go mintNumbers).
func (s *Store) NextNumber(ctx context.Context, owner, name string) (int, error) {
	n, committed, err := s.IncrementEntity(ctx, schema.Counters,
		objstore.Key{Partition: owner, Sort: name}, counterAttr, 1, nil, nil)
	if err != nil {
		return 0, err
	}
	if !committed {
		return 0, fmt.Errorf("counter %s/%s refused its own increment", owner, name)
	}
	return n, nil
}

// ApplyInChunks sends writes a batch at a time and answers how many landed.
// Each chunk commits on its own: the writes are independent, so a partial run
// leaves work a re-run finishes.
func (s *Store) ApplyInChunks(ctx context.Context, what string,
	writes []objstore.Write) (int, error) {
	done := 0
	for len(writes) > 0 {
		n := min(len(writes), objstore.IndexBatchSize)
		committed, err := s.TryWriteEntities(ctx, nil, writes[:n]...)
		if err != nil {
			return done, fmt.Errorf("%s: %w", what, err)
		}
		if !committed {
			return done, fmt.Errorf("%s: a batch of %d was refused, so an item it "+
				"conditions on changed under it", what, n)
		}
		done += n
		writes = writes[n:]
	}
	return done, nil
}
