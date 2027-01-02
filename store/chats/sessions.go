package chats

// sessions.go holds every read and write of `sessions`: one item per (folder,
// topic), carrying that topic's agent session id, where it was forked from, and
// `observed_cursor`, the watermark over the ambient window a prompt is built
// from.
//
// The partition is OwnerRoutd and the folder leads the sort key: nine of the
// ten operations are point operations on one (folder, topic), and the group
// delete purges a folder subtree, which is a begins_with only with the folder
// leading. The folder cannot be the partition, because the per-folder tally on
// the Status page names no folder and enumerating partitions is not an
// operation the interface has (248 items on krons; a session is deleted when a
// topic is reset).
//
// observed_cursor IS ORDERED: it is compared back against message positions,
// so a short value is refused at write time (BUGS L97). forked_at is compared
// by nothing and carries no declaration.

import (
	"context"
	"fmt"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// The attributes a session item carries. `group_folder` and `topic` are the
// coordinate.
const (
	attrSessID     = "session_id"
	attrSessParent = "parent_topic"
	attrSessForked = "forked_at"
)

// sessionKey is the coordinate of one topic's session. A topic may be empty:
// the folder's main timeline.
func sessionKey(folder, topic string) (objstore.Key, error) {
	if folder == "" {
		return objstore.Key{}, fmt.Errorf("session row carries no folder, which is half "+
			"its coordinate (topic %q)", topic)
	}
	return schema.RoutdKey("session", "folder,topic", folder, topic)
}

// sessionItem reads one topic's row.
func sessionItem(ctx context.Context, s *store.Store, folder, topic string) (objstore.Item, bool, error) {
	key, err := sessionKey(folder, topic)
	if err != nil {
		return objstore.Item{}, false, err
	}
	return s.ItemAt(ctx, schema.Sessions, key)
}

// GetSession answers the agent session id persisted for (folder, topic), and
// whether the topic has a row at all.
func GetSession(s *store.Store, folder, topic string) (string, bool) {
	it, ok, err := sessionItem(context.Background(), s, folder, topic)
	if err != nil || !ok {
		return "", false
	}
	return it.Attrs[attrSessID], true
}

// SetSession records the session id a run produced for (folder, topic). It
// writes THAT FIELD ONLY: lineage and the observed cursor are owned by
// EnsureTopicLineage, ForkTopic and AdvanceObservedCursor, which run before a
// topic's first agent turn, so a whole-item Put here would erase a cursor the
// prompt path had already advanced.
func SetSession(s *store.Store, folder, topic, id string) error {
	key, err := sessionKey(folder, topic)
	if err != nil {
		return err
	}
	attrs := map[string]string{}
	schema.SetAttr(attrs, attrSessID, id)
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Merge, Entity: schema.Sessions, Key: key, Attrs: attrs,
	}); err != nil {
		return fmt.Errorf("record the session of %s#%s: %w", folder, topic, err)
	}
	return nil
}

// ClearSessionID takes the session id off (folder, topic) and keeps the rest of
// the row.
func ClearSessionID(s *store.Store, folder, topic string) error {
	key, err := sessionKey(folder, topic)
	if err != nil {
		return err
	}
	// A refusal means that the topic has no row, so it has no id to clear.
	if _, err := s.TryWriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Sessions, Key: key,
		Remove: []string{attrSessID},
	}); err != nil {
		return fmt.Errorf("clear the session of %s#%s: %w", folder, topic, err)
	}
	return nil
}

// EnsureTopicLineage creates the row for (folder, topic) with its lineage when
// the topic has none, and answers whether this call is what created it; the
// caller then copies the parent's transcript. Idempotent; the main topic ("")
// has no parent and is skipped.
//
// THE CHILD INHERITS THE PARENT'S CURSOR, NOT `now`: stamping now discarded the
// channel's whole ambient backlog, so a new thread opened blind to everything
// said before it existed (BUGS L87). The parent's cursor may move between the
// read and the create, and the child then re-shows a message the parent saw,
// which is context rather than a request. The create is still exactly once,
// because the condition and not the read decides it.
func EnsureTopicLineage(s *store.Store, folder, topic, parentTopic, newSessionID string) (bool, error) {
	if topic == "" {
		return false, nil
	}
	key, err := sessionKey(folder, topic)
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	attrs := map[string]string{attrSessForked: core.NowTS()}
	schema.SetAttr(attrs, attrSessID, newSessionID)
	schema.SetAttr(attrs, attrSessParent, parentTopic)
	if parent, ok, perr := sessionItem(ctx, s, folder, parentTopic); perr != nil {
		return false, perr
	} else if ok {
		schema.SetAttr(attrs, schema.AttrSessObservedCursor, parent.Attrs[schema.AttrSessObservedCursor])
	}
	created, err := s.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Put, Entity: schema.Sessions, Key: key, Attrs: attrs,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	})
	if err != nil {
		return false, fmt.Errorf("open the lineage of %s#%s: %w", folder, topic, err)
	}
	return created, nil
}

// DeleteSession drops a topic's continuity: the `/new` reset. Deleting a topic
// that has none is not an error.
func DeleteSession(s *store.Store, folder, topic string) error {
	key, err := sessionKey(folder, topic)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Delete, Entity: schema.Sessions, Key: key,
	}); err != nil {
		return fmt.Errorf("reset the session of %s#%s: %w", folder, topic, err)
	}
	return nil
}

// TopicLineage answers where a topic was forked from and how far its ambient
// window has been consumed.
func TopicLineage(s *store.Store, folder, topic string) (core.TopicLineage, bool) {
	it, ok, err := sessionItem(context.Background(), s, folder, topic)
	if err != nil || !ok {
		return core.TopicLineage{}, false
	}
	out := core.TopicLineage{
		Folder:         folder,
		Topic:          topic,
		ForkedAt:       it.Attrs[attrSessForked],
		ObservedCursor: it.Attrs[schema.AttrSessObservedCursor],
	}
	// THE FORK INSTANT IS WHAT SAYS A PARENT WAS RECORDED, not the parent
	// attribute: a topic forked from the MAIN timeline has the empty string for
	// its parent, which is absent, so it would be indistinguishable from a row
	// with no lineage. The two always travel together (measured: zero rows
	// carry one without the other).
	if forked, has := it.Attrs[attrSessForked]; has {
		parent := it.Attrs[attrSessParent]
		out.ParentTopic = &parent
		out.ForkedAt = forked
	}
	return out, true
}

// AdvanceObservedCursor moves a topic's ambient watermark to ts, and only
// forward: a guarded transition, not an update (store/README.md). It also creates
// the row when the topic has none, because buildAgentPrompt advances the
// cursor BEFORE SetSession creates it; a write that only updated matched
// nothing on a topic's first turn and re-included the whole observed window.
func AdvanceObservedCursor(s *store.Store, folder, topic, ts string) error {
	key, err := sessionKey(folder, topic)
	if err != nil {
		return err
	}
	_, err = s.AdvanceCursor(context.Background(), schema.Sessions, key,
		schema.AttrSessObservedCursor, ts, nil)
	return err
}

// ClearObservedCursor takes a topic's watermark away, so the next prompt fills
// its ambient window from the cap instead of from a fork stamp; the fork path
// calls it when the child could not inherit the parent's transcript. Taking
// the attribute AWAY is the only way to make it missing: an empty string is a
// value the ordered declaration refuses.
func ClearObservedCursor(s *store.Store, folder, topic string) error {
	key, err := sessionKey(folder, topic)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Sessions, Key: key,
		Remove: []string{schema.AttrSessObservedCursor},
	}); err != nil {
		return fmt.Errorf("clear the observed cursor of %s#%s: %w", folder, topic, err)
	}
	return nil
}

// ForkTopic opens child as a fork of parent: a fresh session id, the parent it
// came from, and a cursor at now so the child reads only post-fork context.
// force overwrites an existing child; without it a collision answers
// core.ErrTopicExists, decided by the create's own condition.
func ForkTopic(s *store.Store, folder, parent, child, newSessionID string, force bool) error {
	if child == "" {
		return fmt.Errorf("fork: child topic empty")
	}
	key, err := sessionKey(folder, child)
	if err != nil {
		return err
	}
	now := core.NowTS()
	attrs := map[string]string{attrSessForked: now, schema.AttrSessObservedCursor: now}
	schema.SetAttr(attrs, attrSessID, newSessionID)
	schema.SetAttr(attrs, attrSessParent, parent)
	w := objstore.Write{Op: objstore.Put, Entity: schema.Sessions, Key: key, Attrs: attrs}
	if !force {
		w.Cond = objstore.Cond{Item: objstore.ItemAbsent}
	}
	forked, err := s.TryWriteEntities(context.Background(), nil, w)
	if err != nil {
		return fmt.Errorf("fork %s#%s from #%s: %w", folder, child, parent, err)
	}
	if !force && !forked {
		return core.ErrTopicExists
	}
	return nil
}

// TopicsPerFolder answers how many topics each folder holds: the Status page's
// session tally. The grouping runs here.
func TopicsPerFolder(s *store.Store) (map[string]int, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Sessions, Partition: schema.OwnerRoutd,
	})
	if err != nil {
		return nil, fmt.Errorf("read the sessions: %w", err)
	}
	out := map[string]int{}
	for _, it := range items {
		folder, _, cerr := schema.SessionCoord(it.Key.Sort)
		if cerr != nil {
			return nil, cerr
		}
		out[folder]++
	}
	return out, nil
}
