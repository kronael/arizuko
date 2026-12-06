package groups

// group_watchers.go holds every read and write of `group_watchers`: one item per
// (observer, source) subscription, which is what makes a source folder's inbound
// messages arrive in the observer's prompt as ambient context.
//
// The partition is OwnerRoutd and the observer leads the sort key: the one read
// names the observer alone, so it is a begins_with. The item carries NO
// attributes: the pair IS the fact. Neither folder can be the partition,
// because a group delete purges by observer AND by source, and enumerating
// partitions is not an operation the interface has.
//
// Subscribing is idempotent and not a claim: a refused create is success here,
// where in turn_results.go the identical shape is the whole answer.

import (
	"context"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// watcherKey is the coordinate of one subscription.
func watcherKey(observer, source string) (objstore.Key, error) {
	if observer == "" || source == "" {
		return objstore.Key{}, fmt.Errorf("group watcher carries observer=%q source=%q, and "+
			"both are its coordinate", observer, source)
	}
	return schema.RoutdKey("group watcher", "observer,source", observer, source)
}

// AddGroupWatcher subscribes observer to source's inbound messages as ambient
// context (ROUTING.md). Asking twice is asking for the same state.
func AddGroupWatcher(s *store.Store, observer, source string) error {
	key, err := watcherKey(observer, source)
	if err != nil {
		return err
	}
	// A refusal is the subscription already being there, which is the state
	// the caller asked for.
	if _, err := s.TryWriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Put, Entity: schema.GroupWatchers, Key: key, Attrs: map[string]string{},
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}); err != nil {
		return fmt.Errorf("subscribe %s to %s: %w", observer, source, err)
	}
	return nil
}

// RemoveGroupWatcher cancels the subscription. Cancelling one that is not there
// is not an error.
func RemoveGroupWatcher(s *store.Store, observer, source string) error {
	key, err := watcherKey(observer, source)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Delete, Entity: schema.GroupWatchers, Key: key,
	}); err != nil {
		return fmt.Errorf("unsubscribe %s from %s: %w", observer, source, err)
	}
	return nil
}

// WatchedSources answers the source folders observer is subscribed to, which
// the prompt build splices into its ambient window as a second `messages` read.
func WatchedSources(s *store.Store, observer string) []string {
	sources, err := watchedSources(context.Background(), s, observer)
	if err != nil {
		return nil
	}
	return sources
}

func watchedSources(ctx context.Context, s *store.Store, observer string) ([]string, error) {
	if observer == "" || strings.Contains(observer, schema.KeySep) {
		return nil, fmt.Errorf("observer %q is not half a group-watcher coordinate", observer)
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.GroupWatchers, Partition: schema.OwnerRoutd,
		Key: objstore.KeyPredicate{Op: objstore.PrefixKey, Value: observer + schema.KeySep},
	})
	if err != nil {
		return nil, fmt.Errorf("read what %s watches: %w", observer, err)
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		_, source, cerr := schema.WatcherCoord(it.Key.Sort)
		if cerr != nil {
			return nil, cerr
		}
		out = append(out, source)
	}
	return out, nil
}
