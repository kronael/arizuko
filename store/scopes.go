package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

func scopeBumps(writes []objstore.Write) []objstore.Write {
	var owners []string
	for _, w := range writes {
		owner, ok := schema.ScopedEntities[w.Entity]
		if ok && !slices.Contains(owners, owner) {
			owners = append(owners, owner)
		}
	}
	slices.Sort(owners)
	bumps := make([]objstore.Write, 0, len(owners))
	for _, owner := range owners {
		bumps = append(bumps, objstore.Bump(schema.OwnerScope(owner)))
	}
	return bumps
}

func withBumps(writes []objstore.Write) []objstore.Write {
	return append(slices.Clone(writes), scopeBumps(writes)...)
}

// WriteEntities is the GuardedBatch every writer of a scoped entity issues: the
// caller's writes plus the marker each scoped one moves, in one batch.
//
// EXPORTED because routd writes three of the entities declared here
// (pending_actions, web_routes, installed_packages); a writer that reached
// objstore directly would be invisible to every export (BUGS L264). It returns
// an ERROR and no verdict (file header); a refusal is ErrRefused.
func (s *Store) WriteEntities(ctx context.Context, checks []objstore.Check,
	writes ...objstore.Write) error {
	ok, err := s.TryWriteEntities(ctx, checks, writes...)
	return refusal(ok, err, checks, writes)
}

// TryWriteEntities is WriteEntities for the caller that ASKED a question: the
// name says the false is expected.
func (s *Store) TryWriteEntities(ctx context.Context, checks []objstore.Check,
	writes ...objstore.Write) (bool, error) {
	return s.Obj().GuardedBatch(ctx, checks, withBumps(writes))
}

func (s *Store) TryWriteOwnerEntitiesAt(ctx context.Context, owner string, version objstore.Version, writes []objstore.Write) (bool, error) {
	batch := withBumps(writes)
	if version != "" {
		sc := schema.OwnerScope(owner)
		found := false
		for i := range batch {
			if batch[i].Entity == sc.Entity && batch[i].Key == sc.Key {
				batch[i] = objstore.BumpAt(sc, version)
				found = true
			}
		}
		if !found {
			batch = append(batch, objstore.BumpAt(sc, version))
		}
	}
	return s.Obj().GuardedBatch(ctx, nil, batch)
}

// refusal turns a verdict into the error a must-commit caller gets. It names
// the batch, not the write: committed is ONE bit. A batch of unconditional
// writes can still refuse, because the Bump is an Update against a marker
// nobody created (objstore.EnsureScope); naming the writes tells that apart
// from a missing row in the log.
func refusal(committed bool, err error, checks []objstore.Check, writes []objstore.Write) error {
	if err != nil {
		return err
	}
	if committed {
		return nil
	}
	named := make([]string, 0, len(checks)+len(writes))
	for _, c := range checks {
		named = append(named, "check "+c.Entity+"/"+c.Key.Partition+"/"+c.Key.Sort)
	}
	for _, w := range writes {
		named = append(named, w.Op.String()+" "+w.Entity+"/"+w.Key.Partition+"/"+w.Key.Sort)
	}
	return fmt.Errorf("%w: %s", schema.ErrRefused, strings.Join(named, ", "))
}

// IncrementEntity is objstore.Increment with the marker among its companion
// writes. The version is rendered once and every retry re-sends it: a refused
// attempt wrote nothing.
func (s *Store) IncrementEntity(ctx context.Context, entity string, key objstore.Key,
	attr string, delta int, cond []objstore.Cmp, also []objstore.Write) (int, bool, error) {
	counted := append([]objstore.Write{{Entity: entity, Key: key}}, also...)
	return objstore.Increment(ctx, s.Obj(), entity, key, attr, delta, cond,
		append(slices.Clone(also), scopeBumps(counted)...))
}

// EntityQuerier is one read's handle. Exported because routd's cycle guard
// hands its own handle to MembershipWouldCycle.
type EntityQuerier interface {
	Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error)
}

// PutIfAbsent is the create-if-absent for an opener holding a Driver. It is
// HERE so the write is visible to every consistent read over the scope it
// moves; a refusal is the item already being there.
func PutIfAbsent(ctx context.Context, d objstore.Store, w objstore.Write) error {

	if w.Op != objstore.Merge {
		w.Cond = objstore.Cond{Item: objstore.ItemAbsent}
	}
	_, err := d.GuardedBatch(ctx, nil, withBumps([]objstore.Write{w}))
	return err
}

func ensureScopes(ctx context.Context, d Driver, owner string) error {
	if !slices.Contains(slices.Sorted(maps.Values(schema.ScopedEntities)), owner) {
		return nil
	}
	if err := d.CreateEntity(ctx, schema.ScopeEntity); err != nil {
		return err
	}
	return objstore.EnsureScope(ctx, d, schema.OwnerScope(owner))
}
