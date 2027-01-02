package chats

// chat_reply_state.go holds every read and write of `chat_reply_state`: one item
// per (jid, topic), saying which message a reply threads onto and which folder
// currently holds the conversation.
//
// The partition is OwnerRoutd and the jid leads the sort key. The engaged
// folder is an ATTRIBUTE and not part of the coordinate, even though the group
// delete purges by it (folder_scope.go): a row exists before any folder claims
// it. The engagement list reads the whole partition and applies the live-window
// and subtree tests here (310 items on krons; it drains with the chat).
//
// engaged_until IS ORDERED: the list reads newest deadline first, and the live
// rows carried three widths (BUGS L97). The declaration keeps every value one
// width, so the order is the order of the deadlines.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// The attributes a reply-state item carries. `jid` and `topic` are the
// coordinate and are not among them.
const (
	attrReplyLastID       = "last_reply_id"
	attrReplyDisengagedAt = "disengaged_at"
)

// Engagement is one live conversation window: which folder holds (jid, topic),
// and until when. ROUTING.md.
type Engagement struct {
	JID    string
	Topic  string
	Folder string
	Until  time.Time
}

// ReplyStateKey is the coordinate of one (jid, topic) pair. A topic may be
// empty: that is the chat's main timeline.
func ReplyStateKey(jid, topic string) (objstore.Key, error) {
	if jid == "" {
		return objstore.Key{}, fmt.Errorf("reply state carries no jid, which is half its "+
			"coordinate (topic %q)", topic)
	}
	return schema.RoutdKey("reply state", "jid,topic", jid, topic)
}

// replyStateCoord splits a sort key back into (jid, topic).
func replyStateCoord(sortKey string) (jid, topic string, err error) {
	jid, topic, ok := strings.Cut(sortKey, schema.KeySep)
	if !ok {
		return "", "", fmt.Errorf("reply state %q does not split into (jid, topic)", sortKey)
	}
	return jid, topic, nil
}

// replyStateItem reads one pair's row.
func replyStateItem(ctx context.Context, s *store.Store, jid, topic string) (objstore.Item, bool, error) {
	key, err := ReplyStateKey(jid, topic)
	if err != nil {
		return objstore.Item{}, false, err
	}
	return s.ItemAt(ctx, schema.ChatReplyState, key)
}

// LastReplyID answers the message a reply into (jid, topic) threads onto.
func LastReplyID(s *store.Store, jid, topic string) string {
	it, ok, err := replyStateItem(context.Background(), s, jid, topic)
	if err != nil || !ok {
		return ""
	}
	return core.PlatformMsgID(it.Attrs[attrReplyLastID])
}

// SetLastReply records the thread anchor for (jid, topic), and on the row it
// CREATES the folder that wrote it. THE FOLDER IS WRITTEN ONCE AND NEVER
// OVERWRITTEN: a later reply from a different group would otherwise silently
// take the window over. Only BumpEngagement moves it. An empty anchor leaves
// the stored one alone.
func SetLastReply(s *store.Store, jid, topic, replyID, folder string) error {
	key, err := ReplyStateKey(jid, topic)
	if err != nil {
		return err
	}
	anchor := map[string]string{}
	schema.SetAttr(anchor, attrReplyLastID, replyID)
	born := map[string]string{}
	schema.SetAttr(born, schema.AttrReplyEngagedFolder, folder)
	if len(anchor) == 0 && len(born) == 0 {
		return nil
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Merge, Entity: schema.ChatReplyState, Key: key, Attrs: anchor, Init: born,
	}); err != nil {
		return fmt.Errorf("record the reply anchor of %s#%s: %w", jid, topic, err)
	}
	return nil
}

// BumpEngagement moves the window on (jid, topic) to `until`, claimed by folder.
// A zero `until` ENDS the window, and ending takes the attribute AWAY: absent
// is the only null this model has, and a present cleared deadline would read
// as a window with an unparseable end.
func BumpEngagement(s *store.Store, jid, topic, folder string, until time.Time) error {
	return bumpEngagement(context.Background(), s, jid, topic, folder, until)
}

// BumpEngagementWith is BumpEngagement carrying the caller's OWN writes in the
// same batch, for the operator's /v1/engagement, whose audit row has to commit
// with the window it records (store/README.md).
func BumpEngagementWith(ctx context.Context, s *store.Store, jid, topic, folder string,
	until time.Time, also ...objstore.Write) error {
	return bumpEngagement(ctx, s, jid, topic, folder, until, also...)
}

func bumpEngagement(ctx context.Context, s *store.Store, jid, topic, folder string, until time.Time, also ...objstore.Write) error {
	key, err := ReplyStateKey(jid, topic)
	if err != nil {
		return err
	}
	attrs := map[string]string{}
	var remove []string
	if !until.After(time.Now()) {
		attrs[attrReplyDisengagedAt] = core.NowTS()
	} else {
		remove = append(remove, attrReplyDisengagedAt)
	}
	if until.IsZero() {
		remove = append(remove, schema.AttrReplyEngagedUntil)
	} else {
		attrs[schema.AttrReplyEngagedUntil] = core.TS(until)
	}
	// The merge and the removal are ONE write, so an ended window and its
	// folder land together (five separate writes cost BUGS O1). An EMPTY
	// folder un-claims the window: leaving the attribute alone would let the
	// previous folder keep a window an operator just released.
	if folder == "" {
		remove = append(remove, schema.AttrReplyEngagedFolder)
	} else {
		attrs[schema.AttrReplyEngagedFolder] = folder
	}
	writes := append([]objstore.Write{{
		Op: objstore.Merge, Entity: schema.ChatReplyState, Key: key, Attrs: attrs, Remove: remove,
	}}, also...)
	if err := s.WriteEntities(ctx, nil, writes...); err != nil {
		return fmt.Errorf("move the engagement window on %s#%s: %w", jid, topic, err)
	}
	return nil
}

// EngagementTurn is what RenewEngagement reads of the turn that answered:
// when it started, what triggered it, and the conversation it answers.
type EngagementTurn struct {
	TurnID    string
	StartedAt time.Time
	Trigger   string
	ChatJID   string
	Topic     string
}

// RenewEngagement extends a delivered answer's window unless its turn started
// before an explicit disengage. The source conversation also gates replies
// that create a thread. A scheduled turn never renews engagement.
func RenewEngagement(s *store.Store, tc EngagementTurn, jid, topic, folder string, until time.Time) error {
	if tc.StartedAt.IsZero() {
		return fmt.Errorf("renew engagement: turn %q has no dispatch time", tc.TurnID)
	}
	if core.IsScheduledSender(tc.Trigger) {
		return nil
	}
	key, err := ReplyStateKey(jid, topic)
	if err != nil {
		return err
	}
	ctx := context.Background()
	it, exists, err := replyStateItem(ctx, s, jid, topic)
	if err != nil {
		return err
	}
	cond, blocked, err := renewalCondition(it, tc.StartedAt)
	if err != nil || blocked {
		return err
	}
	w := objstore.Write{
		Op: objstore.Update, Entity: schema.ChatReplyState, Key: key, Cond: cond,
		Attrs:  map[string]string{schema.AttrReplyEngagedUntil: core.TS(until)},
		Remove: []string{attrReplyDisengagedAt},
	}
	if folder != "" {
		w.Attrs[schema.AttrReplyEngagedFolder] = folder
	} else {
		w.Remove = append(w.Remove, schema.AttrReplyEngagedFolder)
	}
	if !exists {
		w.Op = objstore.Put
		w.Remove = nil
		w.Cond = objstore.Cond{Item: objstore.ItemAbsent}
	}
	var checks []objstore.Check
	if tc.ChatJID != jid || tc.Topic != topic {
		source, _, err := replyStateItem(ctx, s, tc.ChatJID, tc.Topic)
		if err != nil {
			return err
		}
		sourceCond, blocked, err := renewalCondition(source, tc.StartedAt)
		if err != nil || blocked {
			return err
		}
		sourceKey, err := ReplyStateKey(tc.ChatJID, tc.Topic)
		if err != nil {
			return err
		}
		checks = append(checks, objstore.Check{Entity: schema.ChatReplyState, Key: sourceKey, Cond: sourceCond})
	}
	// A concurrent disengage refuses renewal and leaves the explicit choice intact.
	_, err = s.TryWriteEntities(ctx, checks, w)
	return err
}

func renewalCondition(it objstore.Item, startedAt time.Time) (objstore.Cond, bool, error) {
	stamp := it.Attrs[attrReplyDisengagedAt]
	cmp := objstore.Cmp{Attr: attrReplyDisengagedAt, Op: objstore.Absent}
	if stamp != "" {
		cleared, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return objstore.Cond{}, false, fmt.Errorf("read disengage time: %w", err)
		}
		if !cleared.Before(startedAt) {
			return objstore.Cond{}, true, nil
		}
		cmp.Op, cmp.Value = objstore.Eq, stamp
	}
	return objstore.Cond{Where: []objstore.Cmp{cmp}}, false, nil
}

// ThreadDisengaged reports whether an explicit stop blocks implicit thread
// participation. A live thread window overrides a root stop.
func ThreadDisengaged(s *store.Store, jid, topic string) (bool, error) {
	for _, keyTopic := range []string{topic, ""} {
		it, _, err := replyStateItem(context.Background(), s, jid, keyTopic)
		if err != nil {
			return false, err
		}
		if _, live := engagementFrom(it.Key.Sort, it.Attrs, time.Now()); live {
			return false, nil
		}
		if it.Attrs[attrReplyDisengagedAt] != "" {
			return true, nil
		}
		if keyTopic == "" {
			break
		}
	}
	return false, nil
}

// ReadEngagement answers the LIVE window on (jid, topic). Not live is: no row, no
// deadline, a deadline this cannot read, or one already past.
func ReadEngagement(s *store.Store, jid, topic string) (Engagement, bool) {
	it, ok, err := replyStateItem(context.Background(), s, jid, topic)
	if err != nil || !ok {
		return Engagement{}, false
	}
	e, live := engagementFrom(it.Key.Sort, it.Attrs, time.Now())
	if !live {
		return Engagement{}, false
	}
	return e, true
}

// LiveEngagements answers every window still open at `now`, newest deadline
// first, INCLUDING a window no folder has claimed: the caller decides who may
// see it, and routd's containment test is descendant(row.folder, caller) rather
// than ownsFolder, which counts an empty target as everyone's.
func LiveEngagements(s *store.Store, now time.Time) ([]Engagement, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.ChatReplyState, Partition: schema.OwnerRoutd,
		Where: []objstore.Cmp{{Attr: schema.AttrReplyEngagedUntil, Op: objstore.Present}},
	})
	if err != nil {
		return nil, fmt.Errorf("read the engagement windows: %w", err)
	}
	out := make([]Engagement, 0, len(items))
	for _, it := range items {
		e, live := engagementFrom(it.Key.Sort, it.Attrs, now)
		if !live {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Until.After(out[j].Until) })
	return out, nil
}

// DisengageThreads ends the windows folder holds on the threads of jid.
func DisengageThreads(ctx context.Context, s *store.Store, jid, folder string) error {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.ChatReplyState, Partition: schema.OwnerRoutd,
		Key:   objstore.KeyPredicate{Op: objstore.PrefixKey, Value: jid + schema.KeySep},
		Where: []objstore.Cmp{{Attr: schema.AttrReplyEngagedFolder, Op: objstore.Eq, Value: folder}},
	})
	if err != nil {
		return fmt.Errorf("read the threads of %s: %w", jid, err)
	}
	for _, it := range items {
		e, live := engagementFrom(it.Key.Sort, it.Attrs, time.Now())
		if !live || e.Topic == "" {
			continue
		}
		if err := bumpEngagement(ctx, s, jid, e.Topic, folder, time.Time{}); err != nil {
			return err
		}
	}
	return nil
}

// engagementFrom reads one item back and reports whether its window is still
// open at `now`. ONE renderer for the point read and the list.
func engagementFrom(sortKey string, attrs map[string]string, now time.Time) (Engagement, bool) {
	jid, topic, err := replyStateCoord(sortKey)
	if err != nil {
		return Engagement{}, false
	}
	e := Engagement{JID: jid, Topic: topic, Folder: attrs[schema.AttrReplyEngagedFolder]}
	until, has := attrs[schema.AttrReplyEngagedUntil]
	if !has {
		return e, false
	}
	t, perr := time.Parse(time.RFC3339Nano, until)
	if perr != nil || !t.After(now) {
		return e, false
	}
	e.Until = t
	return e, true
}
