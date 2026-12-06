package folders

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// PurgeFolderInvites removes onbod invitation authority for a subtree.
func PurgeFolderInvites(ctx context.Context, s *store.Store, folder string) (int, error) {
	swept := 0
	for _, scope := range schema.InviteScopePurge {
		var items []objstore.Item
		var err error
		if scope.Entity == schema.Invites {
			items, err = s.Obj().Query(ctx, objstore.Query{Entity: scope.Entity, Partition: schema.OwnerOnbod})
		} else {
			items, err = objstore.IndexItems(ctx, s.Obj(), schema.InviteRedemptionsIndex, objstore.KeyPredicate{}, 0)
		}
		if err != nil {
			return swept, err
		}
		var writes []objstore.Write
		for _, it := range items {
			target, ok := scope.FolderOf(it)
			if ok && groupfolder.Contains(folder, strings.TrimSuffix(target, "/")) {
				writes = append(writes, objstore.Write{Op: objstore.Delete, Entity: scope.Entity, Key: it.Key})
			}
		}
		if _, err := s.ApplyInChunks(ctx, "purge "+scope.Entity+" of "+folder, writes); err != nil {
			return swept, err
		}
		swept += len(writes)
	}
	return swept, nil
}

// folderPartitionPurge names the entities a folder OWNS A WHOLE PARTITION of.
// `message_folders` is the ambient window `ObservedSince` reads; leaving it
// would hand the next tenant of a re-used path the last one's observed
// messages. The messages themselves stay: the index is what names the folder.
var folderPartitionPurge = []string{schema.MessageFolders}

// purgeFolder removes folder's subtree from every scope. It returns how many
// `groups` items went and, separately, how many rows of every OTHER entity did:
// an orphan sweep counts only in the second, and counting only the first made
// a sweep indistinguishable from a no-op (BUGS L323). The deletes are chunked
// because a large subtree can exceed MaxBatchActions. It also returns the
// folders it owned, read before the purge, so a caller can act on each one.
func purgeFolder(ctx context.Context, s *store.Store, folder string) ([]string, int, int, error) {
	// An empty folder names the subtree of everything.
	if folder == "" {
		return nil, 0, 0, nil
	}
	// Read FIRST, off `groups`, because the loop below deletes those rows.
	children, err := subtreeFolders(ctx, s, folder)
	if err != nil {
		return nil, 0, 0, err
	}
	owned := append([]string{folder}, children...)
	removed, swept := 0, 0
	for _, e := range schema.EntityScopePurge {
		items, err := s.Obj().Query(ctx, objstore.Query{Entity: e.Entity, Partition: schema.OwnerRoutd})
		if err != nil {
			return nil, 0, 0, err
		}
		var writes []objstore.Write
		for _, it := range items {
			v, ok := e.FolderOf(it)
			if !ok {
				continue
			}
			if !groupfolder.Contains(folder, v) {
				continue
			}
			if len(e.Clear) > 0 {
				writes = append(writes, objstore.Write{
					Op: objstore.Update, Entity: e.Entity, Key: it.Key, Remove: e.Clear,
				})
				continue
			}
			writes = append(writes, objstore.Write{
				Op: objstore.Delete, Entity: e.Entity, Key: it.Key,
			})
		}
		if e.Entity == schema.Groups {
			removed = len(writes)
		} else {
			swept += len(writes)
		}
		if _, err := s.ApplyInChunks(ctx, "purge "+e.Entity+" of "+folder, writes); err != nil {
			return nil, 0, 0, err
		}
		if e.Entity == schema.Groups {
			retired, err := turns.RetireFolderTurns(ctx, s, folder)
			if err != nil {
				return nil, 0, 0, err
			}
			swept += retired
		}
	}
	if err := purgeFolderPartitions(ctx, s, owned); err != nil {
		return nil, 0, 0, err
	}
	return owned, removed, swept, nil
}

// purgeFolderPartitions empties the partitions the deleted subtree OWNS. It
// takes the folder list because enumerating partitions is not an operation the
// interface has, and the rows that name them are gone by the time this runs.
func purgeFolderPartitions(ctx context.Context, s *store.Store, folders []string) error {
	for _, entity := range folderPartitionPurge {
		for _, owned := range folders {
			items, err := s.Obj().Query(ctx, objstore.Query{
				Entity: entity, Partition: owned, Project: []string{},
			})
			if err != nil {
				return err
			}
			writes := make([]objstore.Write, 0, len(items))
			for _, it := range items {
				writes = append(writes, objstore.Write{
					Op: objstore.Delete, Entity: entity, Key: it.Key,
				})
			}
			if _, err := s.ApplyInChunks(ctx, "purge "+entity+" of "+owned, writes); err != nil {
				return err
			}
		}
	}
	return nil
}

func subtreeFolders(ctx context.Context, s *store.Store, folder string) ([]string, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Groups, Partition: schema.OwnerRoutd, Project: []string{},
	})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, it := range items {
		if it.Key.Sort != folder && groupfolder.ContainsSep(folder, it.Key.Sort, "/") {
			out = append(out, it.Key.Sort)
		}
	}
	return out, nil
}

// DeleteGroup removes the folder's subtree and every row that confers on it or
// routes into it: the ONE purge, behind `arizuko group rm`, with the scope
// declared once in folder_scope.go.
//
// The purge has to be total. A bare delete of the groups item left tasks the scheduler
// fired forever, each firing read by onbod as a new account to onboard (BUGS
// L66, L67), and an acl row under the path administering the next tenant
// (BUGS L198). The subtree, not the row: a child left behind is an orphan
// holding grants of its own.
//
// It returns the `groups` rows deleted AND the orphan rows swept with them;
// counting only the first made a sweep read as "no group at X" (BUGS L323). A
// subtree holding nothing records no audit row.
func DeleteGroup(s *store.Store, folder string) (int, int, error) {
	_, removed, swept, err := deleteGroup(context.Background(), s, folder)
	return removed, swept, err
}

// DeleteGroupStopping is DeleteGroup plus a stop for the run in each folder the
// purge removed, the folder itself and every folder under it. The purge
// commits first: a folder that still resolves when its run is stopped can be
// dispatched again, so the order is the contract. A stop error does not undo
// the purge, because the rows are gone; the errors of every stop and of the
// audit row come back joined, with the counts. A purge that fails stops
// nothing. `stop` is the caller's, so store never imports the runed client.
func DeleteGroupStopping(ctx context.Context, s *store.Store, folder string, stop func(ctx context.Context, folder string) error) (int, int, error) {
	owned, removed, swept, err := deleteGroup(ctx, s, folder)
	if len(owned) == 0 {
		return removed, swept, err
	}
	errs := []error{err}
	for _, f := range owned {
		if serr := stop(ctx, f); serr != nil {
			errs = append(errs, fmt.Errorf("stop %s: %w", f, serr))
		}
	}
	return removed, swept, errors.Join(errs...)
}

func deleteGroup(ctx context.Context, s *store.Store, folder string) ([]string, int, int, error) {
	// `groups` goes first, which makes the folder unreachable: a failure
	// part-way leaves rows nothing can find, and the next run collects them.
	owned, removed, swept, err := purgeFolder(ctx, s, folder)
	// The error comes FIRST: testing the count first reported a failed query
	// as an empty folder.
	if err != nil {
		return nil, 0, 0, err
	}
	if removed == 0 && swept == 0 {
		return owned, 0, 0, nil
	}
	ev := s.AuditEvent(audit.CategoryMutation, "group.delete", "groups/"+folder, folder)
	ev.ParamsSummary = map[string]any{"groups_removed": removed, "orphans_swept": swept}
	_, rec := audit.WriteFor(ev)
	if err := s.WriteEntities(ctx, nil, rec); err != nil {
		return owned, removed, swept, err
	}
	return owned, removed, swept, nil
}
