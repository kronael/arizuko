package feeds

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
)

// FolderActivity answers how many messages one folder holds and when it last
// took one, empty when it has taken none: one read of the keys of the folder's
// feed, newest first.
func FolderActivity(ctx context.Context, s *store.Store, folder string) (int, string, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.MessageFolders, Partition: folder, Descending: true, Project: []string{},
	})
	if err != nil {
		return 0, "", fmt.Errorf("read %s's messages: %w", folder, err)
	}
	if len(items) == 0 {
		return 0, "", nil
	}
	ts, _, _ := schema.MsgCoord(items[0].Key.Sort)
	return len(items), ts, nil
}

// MarkMessagesObserved records messages as ambient context for a folder; the
// poll loop calls it when the resolved route target is `folder?observe`. It
// stamps the message AND the feed, in one batch per message. A message already
// routed somewhere else moves: its old feed entry goes, so a folder never lists
// a message it no longer holds.
func MarkMessagesObserved(ctx context.Context, s *store.Store, folder string,
	msgs []core.Message) error {
	if folder == "" {
		return errors.New("messages cannot be observed into no folder")
	}
	for _, m := range msgs {
		msgKey, err := messages.MessageKeyOf(m)
		if err != nil {
			return err
		}
		feedKey, err := schema.FolderFeedKey(folder, msgKey)
		if err != nil {
			return err
		}
		committed := false
		for range 16 {
			item, ok, err := s.ItemAt(ctx, schema.Messages, msgKey)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("observe message %s: %w", m.ID, schema.ErrRefused)
			}
			from := item.Attrs[messages.AttrMsgRoutedTo]
			writes := []objstore.Write{{
				Op: objstore.Update, Entity: schema.Messages, Key: msgKey,
				Attrs: map[string]string{messages.AttrMsgRoutedTo: folder, messages.AttrMsgObserved: schema.FlagSet},
				Cond: objstore.Cond{Where: []objstore.Cmp{
					tasks.AttrIs(messages.AttrMsgRoutedTo, from),
				}},
			}}
			if from == folder {
				writes = append(writes, objstore.Write{Op: objstore.Update, Entity: schema.MessageFolders,
					Key: feedKey, Attrs: map[string]string{schema.AttrFeedObserved: schema.FlagSet}})
				committed, err = s.TryWriteEntities(ctx, nil, writes...)
			} else {
				if from != "" {
					oldKey, err := schema.FolderFeedKey(from, msgKey)
					if err != nil {
						return err
					}
					writes = append(writes,
						objstore.Write{Op: objstore.Delete, Entity: schema.MessageFolders, Key: oldKey})
				}
				attrs := map[string]string{schema.AttrFeedChatJID: m.ChatJID, schema.AttrFeedObserved: schema.FlagSet}
				schema.SetAttr(attrs, schema.AttrFeedSender, item.Attrs[messages.AttrMsgSender])
				schema.SetAttr(attrs, schema.AttrFeedBot, item.Attrs[schema.AttrMsgBot])
				writes = append(writes, objstore.Write{
					Op: objstore.Put, Entity: schema.MessageFolders, Key: feedKey, Attrs: attrs,
				})
				committed, err = s.TryWriteEntities(ctx, nil, writes...)
			}
			if err != nil {
				return err
			}
			if committed {
				break
			}
		}
		if !committed {
			return fmt.Errorf("observe message %s: %w", m.ID, schema.ErrRefused)
		}
	}
	return nil
}

// observedFetchFactor is how many feed entries are read for each message the
// window will hold. The feed's own filters narrow to the rows that qualify, so
// the only drop left in the reader is an empty (attachment-only) body; three
// for one covers that and still bounds the read.
const observedFetchFactor = 3

// ObservedSince answers the trailing window of observed messages for a folder
// whose position is strictly after cursor, oldest first. The folder's own
// replies (every topic's) are part of it, so a turn sees what a sibling topic
// already answered (BUGS L527).
//
// THE CURSOR IS A BARE INSTANT and stays one: the read takes the NEWEST
// window, so a cut can only fall at the old end and the newest rendered
// message is always whole. Scheduled-task prompts are excluded: their rows
// land routed_to the folder with is_observed=1, and serving them back to every
// topic re-opened the hole BUGS L54 closed through a second door.
func ObservedSince(ctx context.Context, s *store.Store, folder, cursor string, maxMsgs,
	maxChars int, watched []string) ([]core.Message, error) {
	if maxMsgs <= 0 || maxChars <= 0 {
		return nil, nil
	}
	key := objstore.KeyPredicate{}
	if cursor != "" {
		key = objstore.KeyPredicate{Op: objstore.GeKey, Value: cursor + string(schema.KeySep[0]+1)}
	}
	type read struct {
		partition string
		where     []objstore.Cmp
	}
	reads := []read{
		{folder, []objstore.Cmp{
			{Attr: schema.AttrFeedObserved, Op: objstore.Present},
			{Attr: schema.AttrFeedBot, Op: objstore.Absent},
		}},
		{folder, []objstore.Cmp{{Attr: schema.AttrFeedBot, Op: objstore.Present}}},
	}
	for _, w := range watched {
		reads = append(reads, read{w, []objstore.Cmp{
			{Attr: schema.AttrFeedObserved, Op: objstore.Absent},
			{Attr: schema.AttrFeedBot, Op: objstore.Absent},
		}})
	}
	var found []objstore.Item
	for _, r := range reads {
		items, err := s.Obj().Query(ctx, objstore.Query{
			Entity: schema.MessageFolders, Partition: r.partition,
			Key:        key,
			Where:      r.where,
			Descending: true, Limit: maxMsgs * observedFetchFactor,
		})
		if err != nil {
			return nil, fmt.Errorf("read %s's ambient window: %w", r.partition, err)
		}
		found = append(found, items...)
	}
	schema.SortItemsDescending(found)
	out := make([]core.Message, 0, maxMsgs)
	chars := 0
	for _, it := range found {
		if len(out) >= maxMsgs {
			break
		}
		if core.IsScheduledSender(it.Attrs[schema.AttrFeedSender]) {
			continue
		}
		m, ok, err := messages.MessageBehind(ctx, s, it, schema.AttrFeedChatJID)
		if err != nil {
			return nil, err
		}
		if !ok || m.Content == "" {
			continue
		}
		size := utf8.RuneCountInString(m.Content)
		if chars+size > maxChars {
			break
		}
		chars += size
		out = append(out, m)
	}
	return messages.Reversed(out), nil
}
