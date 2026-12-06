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

	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
)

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

func (s *Store) retireFolderTurns(ctx context.Context, folder string) (int, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: TurnContexts, Partition: OwnerRoutd})
	if err != nil {
		return 0, err
	}
	retiredCount := 0
	for _, item := range items {
		for round := range retryRounds {
			tc, err := turnFrom(item)
			if err != nil {
				return retiredCount, err
			}
			if tc.State == TurnDone || !groupfolder.ContainsSep(folder, tc.Folder, "/") {
				break
			}
			where := []objstore.Cmp{
				{Attr: attrTurnState, Op: objstore.Eq, Value: item.Attrs[attrTurnState]},
				{Attr: attrTurnFolder, Op: objstore.Eq, Value: tc.Folder},
			}
			for attr, value := range map[string]string{"attempt_id": tc.AttemptID, "input_last": tc.InputLast} {
				cmp := objstore.Cmp{Attr: attr, Op: objstore.Eq, Value: value}
				if value == "" {
					cmp.Op = objstore.Absent
				}
				where = append(where, cmp)
			}
			writes := []objstore.Write{{
				Op: objstore.Update, Entity: TurnContexts, Key: item.Key,
				Attrs: map[string]string{attrTurnState: TurnDone, attrTurnRunReturned: flagSet},
				Cond:  objstore.Cond{Where: where},
			}}
			if tc.InputLast != "" {
				key, err := chatKey(tc.ChatJID)
				if err != nil {
					return 0, err
				}
				chat, exists, err := s.itemAt(ctx, Chats, key)
				if err != nil {
					return 0, err
				}
				if !exists {
					writes = append(writes, objstore.Write{Op: objstore.Put, Entity: Chats, Key: key,
						Attrs: map[string]string{AttrChatAgentCursor: tc.InputLast},
						Cond:  objstore.Cond{Item: objstore.ItemAbsent}})
				} else if cursor, present := chat.Attrs[AttrChatAgentCursor]; cursor < tc.InputLast {
					cmp := objstore.Cmp{Attr: AttrChatAgentCursor, Op: objstore.Lt, Value: tc.InputLast}
					if !present {
						cmp.Op = objstore.Absent
					}
					writes = append(writes, objstore.Write{Op: objstore.Update, Entity: Chats, Key: key,
						Attrs: map[string]string{AttrChatAgentCursor: tc.InputLast},
						Cond:  objstore.Cond{Where: []objstore.Cmp{cmp}}})
				}
			}
			retired, err := s.writeTurn(ctx, nil, writes[1:], writes[0])
			if err != nil {
				return 0, err
			}
			if retired {
				retiredCount++
				break
			}
			if round == retryRounds-1 {
				return 0, fmt.Errorf("retire turn %s: binding changed during %d writes", tc.TurnID, retryRounds)
			}
			var exists bool
			item, exists, err = s.itemAt(ctx, TurnContexts, item.Key)
			if err != nil {
				return 0, err
			}
			if !exists {
				break
			}
		}
	}
	return retiredCount, nil
}
