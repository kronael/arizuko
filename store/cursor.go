package store

import (
	"context"
	"fmt"
	"maps"
	"sort"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

// cursorRounds bounds the retry. A round only repeats when another writer
// created the item under this one, so two are enough for any interleave; the
// bound makes an infinite loop impossible.
const cursorRounds = 4

// AdvanceCursor moves one item's ordered attribute to `to` and only forward,
// and reports whether this call is what moved it. seed is what the item
// carries when this call creates it; the cursor itself is added here, so a
// caller cannot seed one value and guard on another.
func (s *Store) AdvanceCursor(ctx context.Context, entity string, key objstore.Key,
	attr, to string, seed map[string]string) (bool, error) {
	if to == "" {
		return false, fmt.Errorf("%s/%s: a cursor may not be advanced to nothing; "+
			"absent is the only null this model has, so clearing one is a Remove",
			entity, key.Sort)
	}
	ahead := map[string]string{attr: to}
	fresh := make(map[string]string, len(seed)+1)
	maps.Copy(fresh, seed)
	fresh[attr] = to
	attempts := []objstore.Write{
		{Op: objstore.Update, Entity: entity, Key: key, Attrs: ahead,
			Cond: objstore.Cond{Where: []objstore.Cmp{{Attr: attr, Op: objstore.Lt, Value: to}}}},
		{Op: objstore.Update, Entity: entity, Key: key, Attrs: ahead,
			Cond: objstore.Cond{Where: []objstore.Cmp{{Attr: attr, Op: objstore.Absent}}}},
		{Op: objstore.Put, Entity: entity, Key: key, Attrs: fresh,
			Cond: objstore.Cond{Item: objstore.ItemAbsent}},
	}
	for range cursorRounds {
		for _, w := range attempts {
			moved, err := s.TryWriteEntities(ctx, nil, w)
			if err != nil {
				return false, fmt.Errorf("advance %s on %s/%s: %w", attr, entity, key.Sort, err)
			}
			if moved {
				return true, nil
			}
		}
		// Every shape refused: a cursor already at or past the target is the
		// idempotent re-call and is done; an item that appeared under the
		// attempts is what the next round takes.
		it, ok, err := s.ItemAt(ctx, entity, key)
		if err != nil {
			return false, err
		}
		if ok && it.Attrs[attr] >= to {
			return false, nil
		}
	}
	return false, fmt.Errorf("advance %s on %s/%s to %q: %d rounds of guarded writes were "+
		"all refused, so the item is being rewritten faster than this can read it",
		attr, entity, key.Sort, to, cursorRounds)
}

// ItemAt reads one item by its whole coordinate.
func (s *Store) ItemAt(ctx context.Context, entity string, key objstore.Key) (objstore.Item, bool, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: entity, Partition: key.Partition,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		return objstore.Item{}, false, fmt.Errorf("read %s/%s: %w", entity, key.Sort, err)
	}
	if len(items) == 0 {
		return objstore.Item{}, false, nil
	}
	return items[0], true, nil
}

func (s *Store) AllChats(ctx context.Context) ([]objstore.Item, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Chats, Partition: schema.OwnerRoutd})
	if err != nil {
		return nil, fmt.Errorf("read the chats: %w", err)
	}
	return items, nil
}

// ChatJIDs answers every chat the instance has seen, in jid order. IT IS THE
// PARTITION LIST every whole-history reader walks: PutMessage opens a chat item
// before the first message of a chat, so no message sits in a partition this
// list does not name.
func (s *Store) ChatJIDs(ctx context.Context) ([]string, error) {
	items, err := s.AllChats(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Key.Sort)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Store) NewestMessageKey(ctx context.Context, jid string) (string, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Messages, Partition: jid, Descending: true, Limit: 1, Project: []string{},
	})
	if err != nil {
		return "", fmt.Errorf("newest message in %s: %w", jid, err)
	}
	if len(items) == 0 {
		return "", nil
	}
	return items[0].Key.Sort, nil
}
