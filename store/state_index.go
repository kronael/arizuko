package store

import (
	"context"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/schema"
)

func (s *Store) MigrateStateIndexes(ctx context.Context) error {
	if err := objstore.Reindex(ctx, s.Obj(), "tasks-v1", []objstore.Query{
		{Entity: schema.ScheduledTasks, Partition: schema.OwnerRoutd},
	}); err != nil {
		return err
	}
	if err := objstore.Reindex(ctx, s.Obj(), "turns-v1", []objstore.Query{
		{Entity: schema.TurnArchive, Partition: schema.OwnerRoutd},
	}); err != nil {
		return err
	}
	if err := objstore.Reindex(ctx, s.Obj(), "outbound-v1", []objstore.Query{{Entity: schema.MessageDelivery, Partition: core.MessageStatusPending}}); err != nil {
		return err
	}
	if err := objstore.Reindex(ctx, s.Obj(), "pairings-v1", []objstore.Query{{Entity: schema.ACLMembership, Partition: schema.OwnerRoutd}}); err != nil {
		return err
	}
	if err := objstore.Reindex(ctx, s.Obj(), "route-tokens-v1", []objstore.Query{{Entity: schema.RouteTokens, Partition: schema.OwnerRoutd}}); err != nil {
		return err
	}
	if err := objstore.Reindex(ctx, s.Obj(), "approvals-v1", []objstore.Query{{Entity: schema.PendingActions, Partition: schema.OwnerRoutd}}); err != nil {
		return err
	}
	marker := objstore.Key{Partition: "migrations", Sort: "messages-v1"}
	if _, done, err := s.ItemAt(ctx, objstore.IndexEntity, marker); err != nil || done {
		return err
	}
	jids, err := s.ChatJIDs(ctx)
	if err != nil {
		return err
	}
	partitions := make([]objstore.Query, 0, len(jids))
	for _, jid := range jids {
		partitions = append(partitions, objstore.Query{Entity: schema.Messages, Partition: jid})
	}
	return objstore.Reindex(ctx, s.Obj(), marker.Sort, partitions)
}
