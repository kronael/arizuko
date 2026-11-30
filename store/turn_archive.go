package store

// turn_archive.go holds `turn_archive`, the turns that finished: `done` or
// `expired` with no status owed. The write that finishes a turn moves its item
// here in the same batch, so `turn_context` holds only the turns still live and
// a read of that partition costs what is live, not every turn ever run (BUGS
// L823). The coordinate is the live one, OwnerRoutd and the turn id: a late
// frame, a delivery retry and `GET /v1/cost?turn_id=` find a finished turn by
// the id alone, and a turn id is a platform message id, which carries no time.

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/kronael/arizuko/objstore"
)

func init() { objstore.OrderedAttr(TurnArchive, AttrTurnStartedAt, tsWidth) }

const retryRounds = 8

func isFinished(attrs map[string]string) bool {
	_, returned := attrs[attrTurnRunReturned]
	return isSettled(attrs) && (returned || attrs[attrTurnState] == TurnExpired)
}

func isSettled(attrs map[string]string) bool {
	_, owed := attrs["status_owed"]
	state := attrs[attrTurnState]
	return !owed && (state == TurnDone || state == TurnExpired)
}

func moveWrites(from, to string, key objstore.Key, cond objstore.Cond, attrs map[string]string) []objstore.Write {
	return []objstore.Write{
		{Op: objstore.Delete, Entity: from, Key: key, Cond: cond},
		{Op: objstore.Put, Entity: to, Key: key, Attrs: attrs},
	}
}

func (s *Store) findTurn(ctx context.Context, key objstore.Key) (string, objstore.Item, bool, error) {
	for _, entity := range []string{TurnContexts, TurnArchive} {
		it, ok, err := s.itemAt(ctx, entity, key)
		if err != nil || ok {
			return entity, it, ok, err
		}
	}
	return "", objstore.Item{}, false, nil
}

func (s *Store) writeTurn(ctx context.Context, checks []objstore.Check, others []objstore.Write,
	w objstore.Write) (bool, error) {
	for range retryRounds {
		from, it, ok, err := s.findTurn(ctx, w.Key)
		if err != nil {
			return false, err
		}
		if !ok {
			return s.TryWriteEntities(ctx, checks, append(others, w)...)
		}
		next := maps.Clone(it.Attrs)
		maps.Copy(next, w.Attrs)
		for _, name := range w.Remove {
			delete(next, name)
		}
		to := TurnContexts
		if isFinished(next) {
			to = TurnArchive
		}
		guarded := w
		guarded.Entity = from
		guarded.Cond.Where = slices.Clone(w.Cond.Where)
		guarded.Cond.Where = append(guarded.Cond.Where, attrIs(objstore.IndexRevision, it.Attrs[objstore.IndexRevision]))
		writes := append(slices.Clone(others), guarded)
		if to != from {
			writes = append(slices.Clone(others), moveWrites(from, to, w.Key, guarded.Cond, next)...)
		}
		written, err := s.TryWriteEntities(ctx, checks, writes...)
		if err != nil || written {
			return written, err
		}
		again, ok, err := s.itemAt(ctx, from, w.Key)
		if err != nil {
			return false, err
		}
		if !ok || maps.Equal(again.Attrs, it.Attrs) {
			return false, nil
		}
	}
	return false, fmt.Errorf("write turn %s: the turn changed during %d writes", w.Key.Sort, retryRounds)
}

func (s *Store) turnItem(ctx context.Context, turnID string) (objstore.Item, bool, error) {
	key, err := turnKey(turnID)
	if err != nil {
		return objstore.Item{}, false, err
	}
	_, it, ok, err := s.findTurn(ctx, key)
	return it, ok, err
}

func (s *Store) archivedTurnsSince(ctx context.Context, since string) ([]objstore.Item, error) {
	return objstore.IndexItems(ctx, s.Obj(), TurnArchive+"/started",
		objstore.KeyPredicate{Op: objstore.GeKey, Value: since}, 0)
}
