package store

import (
	"context"
	"strings"

	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
)

// PurgeFolderInvites removes onbod invitation authority for a subtree.
func (s *Store) PurgeFolderInvites(ctx context.Context, folder string) (int, error) {
	swept := 0
	for _, scope := range inviteScopePurge {
		var items []objstore.Item
		var err error
		if scope.entity == Invites {
			items, err = s.Obj().Query(ctx, objstore.Query{Entity: scope.entity, Partition: OwnerOnbod})
		} else {
			items, err = objstore.IndexItems(ctx, s.Obj(), inviteRedemptionsIndex, objstore.KeyPredicate{}, 0)
		}
		if err != nil {
			return swept, err
		}
		var writes []objstore.Write
		for _, it := range items {
			target, ok := scope.folderOf(it)
			if ok && groupfolder.Contains(folder, strings.TrimSuffix(target, "/")) {
				writes = append(writes, objstore.Write{Op: objstore.Delete, Entity: scope.entity, Key: it.Key})
			}
		}
		if _, err := s.applyInChunks(ctx, "purge "+scope.entity+" of "+folder, writes); err != nil {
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
var folderPartitionPurge = []string{MessageFolders}

// purgeFolder removes folder's subtree from every scope. It returns how many
// `groups` items went and, separately, how many rows of every OTHER entity did:
// an orphan sweep counts only in the second, and counting only the first made
// a sweep indistinguishable from a no-op (BUGS L323). The deletes are chunked
// because a large subtree can exceed MaxBatchActions. It also returns the
// folders it owned, read before the purge, so a caller can act on each one.
func (s *Store) purgeFolder(ctx context.Context, folder string) ([]string, int, int, error) {
	// An empty folder names the subtree of everything.
	if folder == "" {
		return nil, 0, 0, nil
	}
	// Read FIRST, off `groups`, because the loop below deletes those rows.
	children, err := s.subtreeFolders(ctx, folder)
	if err != nil {
		return nil, 0, 0, err
	}
	owned := append([]string{folder}, children...)
	removed, swept := 0, 0
	for _, e := range entityScopePurge {
		items, err := s.Obj().Query(ctx, objstore.Query{Entity: e.entity, Partition: OwnerRoutd})
		if err != nil {
			return nil, 0, 0, err
		}
		var writes []objstore.Write
		for _, it := range items {
			v, ok := e.folderOf(it)
			if !ok {
				continue
			}
			if !groupfolder.Contains(folder, v) {
				continue
			}
			if len(e.clear) > 0 {
				writes = append(writes, objstore.Write{
					Op: objstore.Update, Entity: e.entity, Key: it.Key, Remove: e.clear,
				})
				continue
			}
			writes = append(writes, objstore.Write{
				Op: objstore.Delete, Entity: e.entity, Key: it.Key,
			})
		}
		if e.entity == Groups {
			removed = len(writes)
		} else {
			swept += len(writes)
		}
		if _, err := s.applyInChunks(ctx, "purge "+e.entity+" of "+folder, writes); err != nil {
			return nil, 0, 0, err
		}
		if e.entity == Groups {
			retired, err := s.retireFolderTurns(ctx, folder)
			if err != nil {
				return nil, 0, 0, err
			}
			swept += retired
		}
	}
	if err := s.purgeFolderPartitions(ctx, owned); err != nil {
		return nil, 0, 0, err
	}
	return owned, removed, swept, nil
}

// purgeFolderPartitions empties the partitions the deleted subtree OWNS. It
// takes the folder list because enumerating partitions is not an operation the
// interface has, and the rows that name them are gone by the time this runs.
func (s *Store) purgeFolderPartitions(ctx context.Context, folders []string) error {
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
			if _, err := s.applyInChunks(ctx, "purge "+entity+" of "+owned, writes); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) subtreeFolders(ctx context.Context, folder string) ([]string, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: Groups, Partition: OwnerRoutd, Project: []string{},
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
