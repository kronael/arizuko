package chats

// chats.go holds every read and write of `chats`: one item per chat routd has
// ever seen, carrying the dispatch cursor, the span of a person's input past
// it, the errored flag and the two navigation pins.
//
// The span is `input_first`, the user row appended while none waited past the
// cursor, and `input_last`, the newest user row. Every user-row append writes
// them from the chat read it already makes, so ordering a folder's input
// across chats reads this partition, not every chat's messages (BUGS L827).
//
// The partition is OwnerRoutd and the sort key the jid: a chat has no folder.
// The pins name one, but a chat outlives the folder it points at, so
// folder_scope.go clears the pins and keeps the row. The reads that name
// no jid scan the partition: 136 items on krons, bounded by the chats an
// instance was ever addressed from, never by traffic.
//
// agent_cursor is the one ORDERED attribute and holds a WHOLE MESSAGE KEY,
// `core.TS + KeySep + id`: a bare instant sorts BELOW every message at it, so
// `> cursor` would hand back an answered message once per poll, for ever. The
// instant is fixed width and the id is not, so the declaration is an ordered
// LEAD (BUGS L97).
//
// The two flags are "1" or ABSENT: absent is the only null this model has, and
// a present false flag is a value a tombstone test still finds.

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// The attributes a chat item carries. `jid` is not among them: it is the
// coordinate.
const (
	attrChatErrored       = "errored"
	AttrChatIsGroup       = "is_group"
	attrChatThreadReplies = "thread_replies"
)

func ChatKey(jid string) (objstore.Key, error) {
	if jid == "" {
		return objstore.Key{}, fmt.Errorf("chat row carries no jid, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerRoutd, Sort: jid}, nil
}

func ChatItem(ctx context.Context, s *store.Store, jid string) (objstore.Item, bool, error) {
	key, err := ChatKey(jid)
	if err != nil {
		return objstore.Item{}, false, err
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Chats, Partition: key.Partition,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		return objstore.Item{}, false, fmt.Errorf("read the chat %s: %w", jid, err)
	}
	if len(items) == 0 {
		return objstore.Item{}, false, nil
	}
	return items[0], true, nil
}

// AgentCursor answers how far the dispatch feed has consumed a chat. Empty means
// no turn has ever run on it, which the poll loop reads as "feed from the start".
func AgentCursor(s *store.Store, jid string) (string, error) {
	it, ok, err := ChatItem(context.Background(), s, jid)
	if err != nil || !ok {
		return "", err
	}
	return it.Attrs[schema.AttrChatAgentCursor], nil
}

// SetAgentCursor writes a chat's dispatch watermark, whatever it held: the
// seeding door for tests. The poll loop advances the cursor with a guard.
func SetAgentCursor(s *store.Store, jid, cursor string) error {
	if err := schema.RequireMessageCursor(cursor); err != nil {
		return fmt.Errorf("set the agent cursor of %s: %w", jid, err)
	}
	key, err := ChatKey(jid)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Merge, Entity: schema.Chats, Key: key,
		Attrs: map[string]string{schema.AttrChatAgentCursor: cursor},
	}); err != nil {
		return fmt.Errorf("set the agent cursor of %s: %w", jid, err)
	}
	return nil
}

func AdvanceAgentCursor(s *store.Store, jid, cursor string) error {
	if err := schema.RequireMessageCursor(cursor); err != nil {
		return err
	}
	key, err := ChatKey(jid)
	if err != nil {
		return err
	}

	_, err = s.AdvanceCursor(context.Background(), schema.Chats, key, schema.AttrChatAgentCursor, cursor, nil)
	return err
}

// InputCursorsBefore answers, jid to agent cursor, the chats whose unconsumed
// user rows may sort at or before `before`, a message cursor: every chat
// holding such a row is in the answer. It reads the chats partition, which is
// small, and compares each chat's input span with the bound.
func InputCursorsBefore(ctx context.Context, s *store.Store, before string) (map[string]string, error) {
	if _, _, ok := schema.MsgCoord(before); !ok {
		return nil, fmt.Errorf("invalid input bound %q", before)
	}
	items, err := s.AllChats(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the chats holding input: %w", err)
	}
	out := map[string]string{}
	for _, it := range items {
		cursor := it.Attrs[schema.AttrChatAgentCursor]
		if it.Attrs[schema.AttrChatInputLast] <= cursor {
			continue
		}
		if max(it.Attrs[schema.AttrChatInputFirst], cursor) <= before {
			out[it.Key.Sort] = cursor
		}
	}
	return out, nil
}

// MarkChatErrored records that a run on this chat failed outright. The flag
// surfaces in inspection; it does not block a re-feed, because the cursor
// advancing past the failed batch is the starvation guard.
func MarkChatErrored(s *store.Store, jid string) error {
	key, err := ChatKey(jid)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Merge, Entity: schema.Chats, Key: key,
		Attrs: map[string]string{attrChatErrored: schema.FlagSet},
	}); err != nil {
		return fmt.Errorf("flag %s errored: %w", jid, err)
	}
	return nil
}

// ClearChatErrored takes the flag away. It runs at the clean turn-boundary
// outcome (routd/dispatch.go), NOT at the cursor advance, which the failure
// path also takes. Without a clearer the flag is monotonic for the life of the
// instance (BUGS L304).
func ClearChatErrored(s *store.Store, jid string) error {
	key, err := ChatKey(jid)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Merge, Entity: schema.Chats, Key: key, Remove: []string{attrChatErrored},
	}); err != nil {
		return fmt.Errorf("clear the errored flag of %s: %w", jid, err)
	}
	return nil
}

// ErroredChatJIDs answers which chats carry the errored flag, in jid order.
func ErroredChatJIDs(s *store.Store) ([]string, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Chats, Partition: schema.OwnerRoutd,
		Where: []objstore.Cmp{{Attr: attrChatErrored, Op: objstore.Eq, Value: schema.FlagSet}},
	})
	if err != nil {
		return nil, fmt.Errorf("read the errored chats: %w", err)
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Key.Sort)
	}
	sort.Strings(out)
	return out, nil
}

// SetChatIsGroup records whether a chat is multi-party. False REMOVES the
// attribute rather than writing "0".
func SetChatIsGroup(s *store.Store, jid string, isGroup bool) error {
	key, err := ChatKey(jid)
	if err != nil {
		return err
	}
	write := objstore.Write{Op: objstore.Merge, Entity: schema.Chats, Key: key}
	if isGroup {
		write.Attrs = map[string]string{AttrChatIsGroup: schema.FlagSet}
	} else {
		write.Remove = []string{AttrChatIsGroup}
	}
	if err := s.WriteEntities(context.Background(), nil, write); err != nil {
		return fmt.Errorf("record %s's group chat flag: %w", jid, err)
	}
	return nil
}

// ChatIsGroup reports whether a chat is multi-party. A chat never seen is not.
func ChatIsGroup(s *store.Store, jid string) (bool, error) {
	it, ok, err := ChatItem(context.Background(), s, jid)
	if err != nil || !ok {
		return false, err
	}
	return it.Attrs[AttrChatIsGroup] == schema.FlagSet, nil
}

// ChatThreadReplies returns the chat's preference or its group-chat default.
func ChatThreadReplies(s *store.Store, jid string) (bool, error) {
	it, ok, err := ChatItem(context.Background(), s, jid)
	if err != nil || !ok {
		return false, err
	}
	if value, set := it.Attrs[attrChatThreadReplies]; set {
		switch value {
		case "1":
			return true, nil
		case "0":
			return false, nil
		default:
			return false, fmt.Errorf("chat %s has invalid thread_replies %q", jid, value)
		}
	}
	return it.Attrs[AttrChatIsGroup] == schema.FlagSet, nil
}

// SetChatThreadRepliesInto buffers a preference or clears it to use the default.
func SetChatThreadRepliesInto(s *store.Store, ws *store.WriteSet, jid string, on *bool) error {
	key, err := ChatKey(jid)
	if err != nil {
		return err
	}
	write := objstore.Write{Op: objstore.Merge, Entity: schema.Chats, Key: key}
	if on == nil {
		write.Remove = []string{attrChatThreadReplies}
	} else if *on {
		write.Attrs = map[string]string{attrChatThreadReplies: "1"}
	} else {
		write.Attrs = map[string]string{attrChatThreadReplies: "0"}
	}
	ws.Add(write)
	return nil
}

// StickyPins answers the @group / #topic navigation pins a chat is steered by.
func StickyPins(s *store.Store, jid string) (group, topic string, err error) {
	it, ok, err := ChatItem(context.Background(), s, jid)
	if err != nil || !ok {
		return "", "", err
	}
	return it.Attrs[schema.AttrChatStickyGroup], it.Attrs[schema.AttrChatStickyTopic], nil
}

// SetStickyGroup pins the @group a chat's messages route to, or clears the pin
// when folder is empty.
func SetStickyGroup(s *store.Store, jid, folder string) error {
	return setChatPin(s, jid, schema.AttrChatStickyGroup, folder)
}

// SetStickyTopic pins the #topic a chat's messages land in, or clears the pin
// when topic is empty.
func SetStickyTopic(s *store.Store, jid, topic string) error {
	return setChatPin(s, jid, schema.AttrChatStickyTopic, topic)
}

func setChatPin(s *store.Store, jid, attr, value string) error {
	key, err := ChatKey(jid)
	if err != nil {
		return err
	}
	ctx := context.Background()
	if value == "" {
		if err := clearChatAttrs(ctx, s, key, attr); err != nil {
			return fmt.Errorf("clear %s on %s: %w", attr, jid, err)
		}
		return nil
	}
	if err := s.WriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Merge, Entity: schema.Chats, Key: key,
		Attrs: map[string]string{attr: value},
	}); err != nil {
		return fmt.Errorf("pin %s=%q on %s: %w", attr, value, jid, err)
	}
	return nil
}

func clearChatAttrs(ctx context.Context, s *store.Store, key objstore.Key, attrs ...string) error {
	// A refusal is a chat nobody has seen, which is already clear.
	_, err := s.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Chats, Key: key, Remove: attrs,
	})
	return err
}

// DeriveAgentCursors moves each touched chat's cursor to its newest message, so
// a restored history is not fed to the agent as if it were unread (cmd/arizuko/README.md
// Finding 4). It answers how many cursors moved.
//
// NEVER BACKWARD: the guard is the condition on the write. Each chat's write is
// independent and idempotent, so a run that dies leaves work a re-run
// finishes. ONE BAD CHAT DOES NOT STOP THE REST: the sweep runs every chat it
// can and reports the failures at the end, or the poll loop treats the whole
// remaining history as unread.
func DeriveAgentCursors(ctx context.Context, s *store.Store, touched map[string]bool) (int, error) {
	jids := make([]string, 0, len(touched))
	for jid := range touched {
		jids = append(jids, jid)
	}
	sort.Strings(jids)
	moved := 0
	var failed []string
	for _, jid := range jids {
		newest, err := s.NewestMessageKey(ctx, jid)
		if err != nil {
			return moved, err
		}
		if newest == "" {
			continue
		}
		key, err := ChatKey(jid)
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", jid, err))
			continue
		}
		did, err := s.AdvanceCursor(ctx, schema.Chats, key, schema.AttrChatAgentCursor, newest, nil)
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", jid, err))
			continue
		}
		if did {
			moved++
		}
	}
	if len(failed) > 0 {
		return moved, fmt.Errorf("%d of %d chats kept no cursor, so the poll loop reads their "+
			"restored history as unread: %s", len(failed), len(jids), strings.Join(failed, "; "))
	}
	return moved, nil
}
