package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
)

// The attributes a folder-feed item carries: the pointer, and what the feed
// filters on before it dereferences one.
const (
	attrFeedChatJID  = "chat_jid"
	attrFeedSender   = "sender"
	attrFeedObserved = "is_observed"
	attrFeedBot      = "is_bot_message"
)

func init() { objstore.OrderedLead(MessageFolders, "", tsWidth) }

func folderFeedKey(folder string, msgKey objstore.Key) (objstore.Key, error) {
	if folder == "" {
		return objstore.Key{}, errors.New("folder feed entry carries no folder, which is " +
			"its partition")
	}
	return objstore.Key{Partition: folder, Sort: msgKey.Sort}, nil
}

func folderFeedWrite(msgKey objstore.Key, m core.Message) (objstore.Write, bool, error) {
	if m.RoutedTo == "" {
		return objstore.Write{}, false, nil
	}
	key, err := folderFeedKey(m.RoutedTo, msgKey)
	if err != nil {
		return objstore.Write{}, false, err
	}
	attrs := map[string]string{attrFeedChatJID: m.ChatJID}
	setAttr(attrs, attrFeedSender, m.Sender)
	setFlag(attrs, attrFeedBot, m.BotMsg)
	return objstore.Write{
		Op: objstore.Put, Entity: MessageFolders, Key: key, Attrs: attrs,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}, true, nil
}

// FolderActivity answers how many messages one folder holds and when it last
// took one, empty when it has taken none: one read of the keys of the folder's
// feed, newest first.
func (s *Store) FolderActivity(ctx context.Context, folder string) (int, string, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: MessageFolders, Partition: folder, Descending: true, Project: []string{},
	})
	if err != nil {
		return 0, "", fmt.Errorf("read %s's messages: %w", folder, err)
	}
	if len(items) == 0 {
		return 0, "", nil
	}
	ts, _, _ := MsgCoord(items[0].Key.Sort)
	return len(items), ts, nil
}

// MarkMessagesObserved records messages as ambient context for a folder; the
// poll loop calls it when the resolved route target is `folder?observe`. It
// stamps the message AND the feed, in one batch per message. A message already
// routed somewhere else moves: its old feed entry goes, so a folder never lists
// a message it no longer holds.
func (s *Store) MarkMessagesObserved(ctx context.Context, folder string,
	msgs []core.Message) error {
	if folder == "" {
		return errors.New("messages cannot be observed into no folder")
	}
	for _, m := range msgs {
		msgKey, err := messageKeyOf(m)
		if err != nil {
			return err
		}
		feedKey, err := folderFeedKey(folder, msgKey)
		if err != nil {
			return err
		}
		committed := false
		for range 16 {
			item, ok, err := s.itemAt(ctx, Messages, msgKey)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("observe message %s: %w", m.ID, ErrRefused)
			}
			from := item.Attrs[attrMsgRoutedTo]
			writes := []objstore.Write{{
				Op: objstore.Update, Entity: Messages, Key: msgKey,
				Attrs: map[string]string{attrMsgRoutedTo: folder, attrMsgObserved: flagSet},
				Cond: objstore.Cond{Where: []objstore.Cmp{
					attrIs(attrMsgRoutedTo, from),
				}},
			}}
			if from == folder {
				writes = append(writes, objstore.Write{Op: objstore.Update, Entity: MessageFolders,
					Key: feedKey, Attrs: map[string]string{attrFeedObserved: flagSet}})
				committed, err = s.TryWriteEntities(ctx, nil, writes...)
			} else {
				if from != "" {
					oldKey, err := folderFeedKey(from, msgKey)
					if err != nil {
						return err
					}
					writes = append(writes,
						objstore.Write{Op: objstore.Delete, Entity: MessageFolders, Key: oldKey})
				}
				attrs := map[string]string{attrFeedChatJID: m.ChatJID, attrFeedObserved: flagSet}
				setAttr(attrs, attrFeedSender, item.Attrs[attrMsgSender])
				setAttr(attrs, attrFeedBot, item.Attrs[attrMsgBot])
				writes = append(writes, objstore.Write{
					Op: objstore.Put, Entity: MessageFolders, Key: feedKey, Attrs: attrs,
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
			return fmt.Errorf("observe message %s: %w", m.ID, ErrRefused)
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
func (s *Store) ObservedSince(ctx context.Context, folder, cursor string, maxMsgs,
	maxChars int, watched []string) ([]core.Message, error) {
	if maxMsgs <= 0 || maxChars <= 0 {
		return nil, nil
	}
	key := objstore.KeyPredicate{}
	if cursor != "" {
		key = objstore.KeyPredicate{Op: objstore.GeKey, Value: cursor + string(KeySep[0]+1)}
	}
	type read struct {
		partition string
		where     []objstore.Cmp
	}
	reads := []read{
		{folder, []objstore.Cmp{
			{Attr: attrFeedObserved, Op: objstore.Present},
			{Attr: attrFeedBot, Op: objstore.Absent},
		}},
		{folder, []objstore.Cmp{{Attr: attrFeedBot, Op: objstore.Present}}},
	}
	for _, w := range watched {
		reads = append(reads, read{w, []objstore.Cmp{
			{Attr: attrFeedObserved, Op: objstore.Absent},
			{Attr: attrFeedBot, Op: objstore.Absent},
		}})
	}
	var found []objstore.Item
	for _, r := range reads {
		items, err := s.Obj().Query(ctx, objstore.Query{
			Entity: MessageFolders, Partition: r.partition,
			Key:        key,
			Where:      r.where,
			Descending: true, Limit: maxMsgs * observedFetchFactor,
		})
		if err != nil {
			return nil, fmt.Errorf("read %s's ambient window: %w", r.partition, err)
		}
		found = append(found, items...)
	}
	sortItemsDescending(found)
	out := make([]core.Message, 0, maxMsgs)
	chars := 0
	for _, it := range found {
		if len(out) >= maxMsgs {
			break
		}
		if core.IsScheduledSender(it.Attrs[attrFeedSender]) {
			continue
		}
		m, ok, err := s.messageBehind(ctx, it, attrFeedChatJID)
		if err != nil {
			return nil, err
		}
		if !ok || m.Content == "" {
			continue
		}
		if chars+len(m.Content) > maxChars {
			break
		}
		chars += len(m.Content)
		out = append(out, m)
	}
	return reversed(out), nil
}

func (s *Store) messageBehind(ctx context.Context, it objstore.Item, chatAttr string) (core.Message, bool, error) {
	chatJID := it.Attrs[chatAttr]
	if chatJID == "" {
		return core.Message{}, false, fmt.Errorf("item %s/%s names no chat, so the message "+
			"it points at cannot be read", it.Key.Partition, it.Key.Sort)
	}
	found, ok, err := s.itemAt(ctx, Messages, objstore.Key{Partition: chatJID, Sort: it.Key.Sort})
	if err != nil || !ok {
		return core.Message{}, false, err
	}
	return messageFrom(found), true, nil
}
