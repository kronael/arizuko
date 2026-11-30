package store

// messages.go holds every read and write of `messages`: one item per message
// routd has ever appended, inbound and outbound alike.
//
// The partition is the chat and the sort key `core.TS + KeySep + id`; the
// largest chat partition is 10,688 rows on krons against 24,013 in the table.
// The id is in the key because the instant is not unique: 245 pairs share one
// instant inside one chat on krons, and a time-only key would put two messages
// on one item. The fixed-width instant decides the order and the id breaks the
// tie (objstore.OrderedLead).
//
// THE CURSOR IS A WHOLE KEY: a bare instant sorts BELOW every message at it,
// so `> cursor` would feed a message at exactly the cursor instant once per
// poll, for ever (messages_migrate_test.go).
//
// THE LOG IS APPEND-ORDERED: a live append takes the chat's next position,
// never one at or below the row the chat already ends on (appendInstant). The
// archive's restore writes items directly and is NOT this door.
//
// platform_id stays here, because MessageByID resolves a reply's parent BY it
// inside this partition. `status` and `delivery_attempts` are the mutable half
// and live in message_delivery.go.

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/router"
)

// The attributes a message item carries. The chat, the instant and the id are
// the coordinate and are not among them.
const (
	attrMsgSender        = "sender"
	attrMsgSenderName    = "sender_name"
	attrMsgContent       = "content"
	attrMsgFromMe        = "is_from_me"
	attrMsgBot           = "is_bot_message"
	attrMsgForwardedFrom = "forwarded_from"
	attrMsgReplyToID     = "reply_to_id"
	attrMsgReplyToText   = "reply_to_text"
	attrMsgReplyToSender = "reply_to_sender"
	attrMsgTopic         = "topic"
	attrMsgTitle         = "title"
	attrMsgRoutedTo      = "routed_to"
	attrMsgVerb          = "verb"
	attrMsgAttachments   = "attachments"
	attrMsgSource        = "source"
	attrMsgObserved      = "is_observed"
	attrMsgTurnID        = "turn_id"
	attrMsgChatName      = "chat_name"
	attrMsgErrored       = "errored"
	attrMsgLinkContext   = "link_context"
	attrMsgHops          = "hops"
	AttrMsgPlatformID    = "platform_id"
)

// The ordered declaration is what makes a message key a position: every driver
// refuses a key whose instant is short (BUGS L97).
func init() { objstore.OrderedLead(Messages, "", tsWidth) }

// MsgStamp assembles a message's position from a rendered instant and its id,
// so every writer of one builds one shape.
func MsgStamp(ts, id string) string { return ts + KeySep + id }

// MsgCoord splits a position back into the instant and the id. A key that does
// not split names an item nobody wrote.
func MsgCoord(sortKey string) (ts, id string, ok bool) {
	return strings.Cut(sortKey, KeySep)
}

func requireMessageCursor(cursor string) error {
	if len(cursor) <= tsWidth || cursor[tsWidth] != KeySep[0] {
		return fmt.Errorf("%q is not a message position: a cursor carries the instant, the "+
			"separator and the id, and a bare instant sorts below every message at it, so the "+
			"poll loop would feed that instant again on every tick", cursor)
	}
	return nil
}

// MessageCursor is the position a consumer records after it has taken a
// message: the message's own key.
func MessageCursor(m core.Message) string { return MsgStamp(core.TS(m.Timestamp), m.ID) }

// CursorInstant reads the instant out of a cursor, for the readers that ask
// when rather than where.
func CursorInstant(cursor string) (time.Time, bool) {
	ts, _, ok := MsgCoord(cursor)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	return t, err == nil
}

func msgStampAt(t time.Time) string { return core.TS(t) }

func msgStampPast(t time.Time) string { return core.TS(t) + string(KeySep[0]+1) }

// MessageKey is the coordinate of one message, built from the values a caller
// holds rather than from an id alone; every caller in the tree holds the chat
// too.
func MessageKey(chatJID, ts, id string) (objstore.Key, error) {
	if chatJID == "" {
		return objstore.Key{}, fmt.Errorf("message %q carries no chat, which is its "+
			"partition", id)
	}
	if len(ts) != tsWidth {
		return objstore.Key{}, fmt.Errorf("message %q carries the instant %q, which is %d "+
			"bytes and a position's instant is %d; the chat is read in time order, so a short "+
			"one sorts into the wrong place instead of failing (BUGS L97)", id, ts, len(ts), tsWidth)
	}
	if id == "" {
		return objstore.Key{}, fmt.Errorf("message at %s carries no id, and the id is what "+
			"keeps two messages of one instant apart", ts)
	}
	if strings.Contains(id, KeySep) {
		return objstore.Key{}, fmt.Errorf("message id %q carries the separator that divides "+
			"the two halves of its position", id)
	}
	return objstore.Key{Partition: chatJID, Sort: MsgStamp(ts, id)}, nil
}

func messageKeyOf(m core.Message) (objstore.Key, error) {
	return MessageKey(m.ChatJID, core.TS(m.Timestamp), m.ID)
}

func messageAttrs(m core.Message) map[string]string {
	attrs := map[string]string{}
	setAttr(attrs, "status_send_key", m.StatusSendKey)
	setAttr(attrs, "status_phase", m.StatusPhase)
	if m.StatusRevision > 0 {
		attrs["status_revision"] = strconv.Itoa(m.StatusRevision)
	}
	if m.Hops > 0 {
		attrs[attrMsgHops] = strconv.Itoa(m.Hops)
	}
	setAttr(attrs, attrMsgSender, m.Sender)
	setAttr(attrs, attrMsgSenderName, m.Name)
	setAttr(attrs, attrMsgContent, m.Content)
	setAttr(attrs, attrMsgForwardedFrom, m.ForwardedFrom)
	setAttr(attrs, attrMsgReplyToID, m.ReplyToID)
	setAttr(attrs, attrMsgReplyToText, m.ReplyToText)
	setAttr(attrs, attrMsgReplyToSender, m.ReplyToSender)
	setAttr(attrs, attrMsgTopic, m.Topic)
	setAttr(attrs, attrMsgTitle, m.Title)
	setAttr(attrs, attrMsgRoutedTo, m.RoutedTo)
	setAttr(attrs, attrMsgVerb, defaultVerb(m.Verb))
	setAttr(attrs, attrMsgAttachments, m.Attachments)
	setAttr(attrs, attrMsgSource, m.Source)
	setAttr(attrs, attrMsgTurnID, m.TurnID)
	setAttr(attrs, attrMsgChatName, m.ChatName)
	setAttr(attrs, attrMsgLinkContext, m.LinkContext)
	setAttr(attrs, AttrMsgPlatformID, m.PlatformID)
	setFlag(attrs, attrMsgFromMe, m.FromMe)
	setFlag(attrs, attrMsgBot, m.BotMsg)
	setFlag(attrs, attrMsgErrored, m.Errored)
	return attrs
}

func messageFrom(it objstore.Item) core.Message {
	ts, id, _ := MsgCoord(it.Key.Sort)
	m := core.Message{
		ID:            id,
		StatusPhase:   it.Attrs["status_phase"],
		StatusSendKey: it.Attrs["status_send_key"],
		ChatJID:       it.Key.Partition,
		Sender:        it.Attrs[attrMsgSender],
		Name:          it.Attrs[attrMsgSenderName],
		Content:       it.Attrs[attrMsgContent],
		ForwardedFrom: it.Attrs[attrMsgForwardedFrom],
		ReplyToID:     it.Attrs[attrMsgReplyToID],
		ReplyToText:   it.Attrs[attrMsgReplyToText],
		ReplyToSender: it.Attrs[attrMsgReplyToSender],
		Topic:         it.Attrs[attrMsgTopic],
		Title:         it.Attrs[attrMsgTitle],
		RoutedTo:      it.Attrs[attrMsgRoutedTo],
		Verb:          it.Attrs[attrMsgVerb],
		Attachments:   it.Attrs[attrMsgAttachments],
		Source:        it.Attrs[attrMsgSource],
		TurnID:        it.Attrs[attrMsgTurnID],
		ChatName:      it.Attrs[attrMsgChatName],
		LinkContext:   it.Attrs[attrMsgLinkContext],
		PlatformID:    it.Attrs[AttrMsgPlatformID],
		FromMe:        it.Attrs[attrMsgFromMe] == flagSet,
		BotMsg:        it.Attrs[attrMsgBot] == flagSet,
		Errored:       it.Attrs[attrMsgErrored] == flagSet,
	}
	m.StatusRevision, _ = strconv.Atoi(it.Attrs["status_revision"])
	m.Hops, _ = strconv.Atoi(it.Attrs[attrMsgHops])
	m.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
	return m
}

func messagesFrom(items []objstore.Item) []core.Message {
	out := make([]core.Message, 0, len(items))
	for _, it := range items {
		out = append(out, messageFrom(it))
	}
	return out
}

func setFlag(attrs map[string]string, name string, on bool) {
	if on {
		attrs[name] = flagSet
	}
}

func defaultVerb(v string) string {
	if v == "" {
		return "message"
	}
	return v
}

// PutMessage appends one message and the index entries it belongs in, in ONE
// batch. routd is the only writer. A DUPLICATE ID IS A NO-OP: the first row is
// authoritative. The condition is on the message item, and a refusal takes the
// indexes with it, so a re-delivered message cannot double-count a folder.
func (s *Store) PutMessage(m core.Message) error {
	_, err := s.AppendMessage(m)
	return err
}

// AppendMessage is PutMessage answering the row AS STORED: appendInstant moves
// the instant when the caller's own would bury the row, and a caller that
// addresses the row afterwards has to hold the one the append took.
func (s *Store) AppendMessage(m core.Message) (core.Message, error) {
	return s.putMessage(context.Background(), m, core.MessageStatusSent, messageOptions{})
}

type messageOptions struct {
	exact    bool
	delivery map[string]string
	also     []objstore.Write
	// inbound removes the accepted row this append consumes: with the batch,
	// and alone when the id is already stored.
	inbound *objstore.Write
	// isGroup is the chat classification the sender stated.
	isGroup *bool
	// routes is the route table; the caller read it when hasRoutes is set.
	routes    []core.Route
	hasRoutes bool
}

func (s *Store) putMessage(ctx context.Context, m core.Message, status string, options messageOptions) (core.Message, error) {
	if !m.BotMsg && !options.hasRoutes {
		routes, err := s.RouteTable()
		if err != nil {
			return m, err
		}
		options.routes, options.hasRoutes = routes, true
	}
	for range 16 {
		stored, retry, err := s.appendMessage(ctx, m, status, options)
		if !retry {
			return stored, err
		}
	}
	return m, fmt.Errorf("append message %s: chat changed during every attempt", m.ID)
}

func (s *Store) appendMessage(ctx context.Context, m core.Message, status string, options messageOptions) (core.Message, bool, error) {
	if m.Timestamp.IsZero() {
		return m, false, fmt.Errorf("message %s in %s carries no instant, and the instant is half its "+
			"position", m.ID, m.ChatJID)
	}
	if !options.exact {
		if existing, ok, err := s.messageAt(ctx, m.ChatJID, m.ID); err != nil {
			return m, false, err
		} else if ok {
			return messageFrom(existing), false, s.settleInbound(ctx, options)
		}
	}
	chat, chatExists, err := s.chatItemVia(ctx, m.ChatJID)
	if err != nil {
		return m, false, err
	}
	nativeTopic := m.Topic
	checkpoint := m.BotMsg && m.Sender == SystemSender && strings.HasPrefix(m.ID, core.CheckpointPrefix)
	if m.Topic == "" && !checkpoint {
		m.Topic = chat.Attrs[AttrChatStickyTopic]
	}
	if !m.BotMsg {
		probe := m
		probe.Topic = nativeTopic
		if target := router.ResolveRouteTarget(probe, options.routes); target.HasTopic {
			m.Topic = target.Topic
		}
	}
	chatKey, err := chatKey(m.ChatJID)
	if err != nil {
		return m, false, err
	}
	if !options.exact {
		m.Timestamp, err = s.appendInstant(ctx, m)
		if err != nil {
			return m, false, err
		}
	}
	key, err := messageKeyOf(m)
	if err != nil {
		return m, false, err
	}
	chatFlags := map[string]string{}
	if !m.BotMsg {
		chatFlags[attrChatInputLast] = key.Sort
		if chat.Attrs[attrChatInputLast] <= chat.Attrs[AttrChatAgentCursor] {
			chatFlags[attrChatInputFirst] = key.Sort
		}
	}
	var chatDrops []string
	if options.isGroup != nil && *options.isGroup != (chat.Attrs[attrChatIsGroup] == flagSet) {
		if *options.isGroup {
			chatFlags[attrChatIsGroup] = flagSet
		} else {
			chatDrops = []string{attrChatIsGroup}
		}
	}
	writes := []objstore.Write{{
		Op: objstore.Merge, Entity: Chats, Key: chatKey, Attrs: chatFlags, Remove: chatDrops,
	}, {
		Op: objstore.Put, Entity: Messages, Key: key, Attrs: messageAttrs(m),
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}}
	if !m.BotMsg {
		writes[0].Op = objstore.Update
		writes[0].Cond = objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{attrIs(objstore.IndexRevision, chat.Attrs[objstore.IndexRevision])}}
		if !chatExists {
			writes[0].Op = objstore.Put
			writes[0].Cond = objstore.Cond{Item: objstore.ItemAbsent}
		}
	}
	writes = append(writes, activityWrite(key, m))
	if w, ok := deliveryWrite(key, m, status, 0); ok {
		maps.Copy(w.Attrs, options.delivery)
		if options.delivery != nil && status == core.MessageStatusFailed {
			delete(w.Attrs, "next_attempt_at")
		}
		writes = append(writes, w)
	}
	writes = append(writes, options.also...)
	if options.inbound != nil {
		writes = append(writes, *options.inbound)
	}
	folderWrite, counted, err := folderFeedWrite(key, m)
	if err != nil {
		return m, false, err
	}
	var committed bool
	if counted {
		committed, err = s.tryCountFolderMessageBy(ctx, m.RoutedTo, 1, append(writes, folderWrite))
	} else {
		committed, err = s.TryWriteEntities(ctx, nil, writes...)
	}
	if err != nil || committed {
		return m, false, err
	}
	if existing, ok, err := s.messageAt(ctx, m.ChatJID, m.ID); err != nil || ok {
		if err != nil {
			return m, false, err
		}
		return messageFrom(existing), false, s.settleInbound(ctx, options)
	}
	current, exists, err := s.chatItemVia(ctx, m.ChatJID)
	if err != nil {
		return m, false, err
	}
	if exists != chatExists || current.Attrs[objstore.IndexRevision] != chat.Attrs[objstore.IndexRevision] {
		return m, true, nil
	}
	return m, false, ErrRefused
}

// appendInstant answers the instant a live append takes: the writer's own, or
// one nanosecond past the chat's newest row when the writer's own would put
// the new row at or below it.
//
// THE DISPATCH CURSOR IS A HIGH-WATER MARK, so a row written BELOW it is never
// fed. A steer re-injection carrying the host clock landed behind a platform
// second three ahead, with no ack and a leaked elevation (BUGS L102); a row of
// the same second as the batch tail with a lesser id lost eleven of twelve
// documents (BUGS L103). One floor answers both, the chat's newest position
// rather than its cursor, because the cursor has not moved when a steer
// re-injects. The cost is one key-only read; the window left is microseconds.
// A clamped row is still the caller's row: only the instant moves, by a
// nanosecond from a value the platform had already rounded to a second.
func (s *Store) appendInstant(ctx context.Context, m core.Message) (time.Time, error) {
	own := MsgStamp(core.TS(m.Timestamp), m.ID)
	floor, err := s.newestMessageKey(ctx, m.ChatJID)
	if err != nil {
		return time.Time{}, err
	}
	if floor == "" || own > floor {
		return m.Timestamp, nil
	}
	at, _, ok := MsgCoord(floor)
	if !ok {
		return time.Time{}, fmt.Errorf("%s ends on %q, which is not a message position, so "+
			"there is no instant to append past", m.ChatJID, floor)
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s ends at %q, which is not an instant: %w",
			m.ChatJID, at, err)
	}
	return t.Add(time.Nanosecond), nil
}

// The senders arizuko writes on its own behalf. A person's sender is always
// platform-qualified; these are the platform addressing itself.
const SystemSender = "system"
const DelegateSender = "delegate"

// SyntheticSenders is the whole set, declared once beside the writer. The
// answering read (routd/answering.go) is its reader: a migration storm's 55
// `system` prompts would otherwise be 55 people waiting.
var SyntheticSenders = []string{
	SystemSender, "escalate", DelegateSender,
}

// MaxHops bounds agent-to-agent turns: a message an agent turn writes to start
// another turn is one hop further than the turn's furthest input, and one that
// would reach MaxHops is refused. 2 allows one delegation: a person asks A, A
// sends to B, and B can answer but cannot start another turn (BUGS L807).
const MaxHops = 2

func PostGroup(putMessage func(core.Message) error, folder, text, origin string) (string, error) {
	id := core.MsgID("send")
	err := putMessage(core.Message{
		ID: id, ChatJID: folder, Sender: DelegateSender,
		Content: text, Timestamp: time.Now().UTC(), ForwardedFrom: origin,
	})
	return id, err
}

// NewMessagesForChat answers a chat's messages after its own watermark, oldest
// first: the poll loop's feed. The cursor is a whole message key and the read
// is `> cursor`. An empty cursor feeds the chat from the start.
func (s *Store) NewMessagesForChat(ctx context.Context, jid, cursor string,
	limit int) ([]core.Message, error) {
	key := objstore.KeyPredicate{}
	if cursor != "" {
		key = objstore.KeyPredicate{Op: objstore.GtKey, Value: cursor}
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: Messages, Partition: jid, Key: key, Limit: limit,
		Where: []objstore.Cmp{{Attr: attrMsgVerb, Op: objstore.Ne, Value: verbStatus}},
	})
	if err != nil {
		return nil, fmt.Errorf("read new messages in %s: %w", jid, err)
	}
	return messagesFrom(items), nil
}

// MessagesSince answers one chat's messages strictly after an instant, oldest
// first.
func (s *Store) MessagesSince(jid string, since time.Time) ([]core.Message, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: Messages, Partition: jid,
		Key: objstore.KeyPredicate{Op: objstore.GeKey, Value: msgStampPast(since)},
	})
	if err != nil {
		return nil, fmt.Errorf("read %s since %s: %w", jid, core.TS(since), err)
	}
	return messagesFrom(items), nil
}

// MessagesBefore answers one chat's messages older than an instant, oldest
// first: the page is read newest-first from the end and then reversed.
func (s *Store) MessagesBefore(jid string, before time.Time, limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	if before.IsZero() {
		before = time.Now()
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: Messages, Partition: jid,
		Key:        objstore.KeyPredicate{Op: objstore.LtKey, Value: msgStampAt(before)},
		Descending: true, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read %s before %s: %w", jid, core.TS(before), err)
	}
	return reversed(messagesFrom(items)), nil
}

// MessagesByThread answers one (chat, topic)'s messages older than an instant,
// NEWEST first: the order the web transcript pages backwards in.
func (s *Store) MessagesByThread(jid, topic string, before time.Time,
	limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if before.IsZero() {
		before = time.Now()
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: Messages, Partition: jid,
		Key:        objstore.KeyPredicate{Op: objstore.LtKey, Value: msgStampAt(before)},
		Where:      []objstore.Cmp{{Attr: attrMsgTopic, Op: objstore.Eq, Value: topic}, {Attr: attrMsgVerb, Op: objstore.Ne, Value: verbStatus}},
		Descending: true, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read %s#%s before %s: %w", jid, topic, core.TS(before), err)
	}
	return messagesFrom(items), nil
}

func webChatJID(folder string) string { return groupfolder.WebJID(folder) }

// MessagesByTopic is MessagesByThread on a folder's web chat.
func (s *Store) MessagesByTopic(folder, topic string, before time.Time,
	limit int) ([]core.Message, error) {
	return s.MessagesByThread(webChatJID(folder), topic, before, limit)
}

// MessagesSinceTopic answers one (chat, topic)'s messages strictly after an
// instant, oldest first.
func (s *Store) MessagesSinceTopic(jid, topic string, after time.Time,
	limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: Messages, Partition: jid,
		Key:   objstore.KeyPredicate{Op: objstore.GeKey, Value: msgStampPast(after)},
		Where: []objstore.Cmp{{Attr: attrMsgTopic, Op: objstore.Eq, Value: topic}, {Attr: attrMsgVerb, Op: objstore.Ne, Value: verbStatus}},
		Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read %s#%s since %s: %w", jid, topic, core.TS(after), err)
	}
	return messagesFrom(items), nil
}

func (s *Store) ActiveProgress(chatJID, topic, turnID string) ([]core.Message, error) {
	if chatJID == "" {
		return nil, nil
	}
	var items []objstore.Item
	var err error
	if turnID != "" {
		items, err = objstore.QueryIndex(context.Background(), s.Obj(), objstore.Query{Partition: indexPartition("message/status", chatJID, turnID), Descending: true})
	} else {
		items, err = s.Obj().Query(context.Background(), objstore.Query{Entity: Messages, Partition: chatJID,
			Where: []objstore.Cmp{{Attr: attrMsgBot, Op: objstore.Present}, {Attr: attrMsgVerb, Op: objstore.Eq, Value: verbStatus}, {Attr: attrMsgTopic, Op: objstore.Eq, Value: topic}}, Descending: true})
	}
	if err != nil {
		return nil, err
	}
	var out []core.Message
	seen := make(map[string]bool)
	for _, msg := range messagesFrom(items) {
		if !msg.BotMsg || msg.TurnID == "" || seen[msg.TurnID] {
			continue
		}
		seen[msg.TurnID] = true
		switch msg.StatusPhase {
		case "final":
			out = append(out, msg)
			continue
		case "cleared":
			continue
		}
		key, err := turnKey(msg.TurnID)
		if err != nil {
			return nil, err
		}
		item, ok, err := s.itemAt(context.Background(), TurnContexts, key)
		if err != nil {
			return nil, err
		}
		if ok && IsActiveTurnState(item.Attrs[attrTurnState]) {
			out = append(out, msg)
		}
	}
	return out, nil
}

// BotRepliesSince answers the agent's outbound rows on a chat after an instant,
// oldest first, for `arizuko send`.
func (s *Store) BotRepliesSince(jid string, since time.Time, limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	items, err := objstore.QueryIndex(context.Background(), s.Obj(), objstore.Query{Partition: indexPartition("message/bot", jid), Key: objstore.KeyPredicate{Op: objstore.GeKey, Value: msgStampPast(since)}, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("read %s's bot replies since %s: %w", jid, core.TS(since), err)
	}
	return messagesFrom(items), nil
}

func reversed(msgs []core.Message) []core.Message {
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs
}

// TopicSummary is one thread of a folder's web chat, as the topic list renders
// it.
type TopicSummary struct {
	ID           string
	Preview      string
	LastAt       time.Time
	MessageCount int
}

// topicPreviewChars is how much of a topic's opening line the list shows.
const topicPreviewChars = 80

// maxTopics bounds the topic list.
const maxTopics = 100

// Topics answers a folder's web-chat threads, most recently active first. The
// grouping is the reader's; a web chat is one chat, which bounds it.
func (s *Store) Topics(folder string) ([]TopicSummary, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: Messages, Partition: webChatJID(folder),
	})
	if err != nil {
		return nil, fmt.Errorf("read %s's topics: %w", folder, err)
	}
	byTopic := map[string]*TopicSummary{}
	for _, it := range items {
		topic := it.Attrs[attrMsgTopic]
		if topic == "" {
			continue
		}
		t, seen := byTopic[topic]
		if !seen {
			t = &TopicSummary{ID: topic, Preview: it.Attrs[attrMsgContent]}
			byTopic[topic] = t
		}
		t.MessageCount++
		if ts, _, ok := MsgCoord(it.Key.Sort); ok {
			t.LastAt, _ = time.Parse(time.RFC3339Nano, ts)
		}
	}
	out := make([]TopicSummary, 0, len(byTopic))
	for _, t := range byTopic {
		t.Preview = truncateRunes(t.Preview, topicPreviewChars)
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	if len(out) > maxTopics {
		out = out[:maxTopics]
	}
	return out, nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// messageAt reads one message of a chat by its id. The id is the TAIL of the
// key, so this is a partition read with the id compared in the reader; the
// chat bounds it at 10,688 on krons.
func (s *Store) messageAt(ctx context.Context, jid, id string) (objstore.Item, bool, error) {
	if jid == "" || id == "" {
		return objstore.Item{}, false, nil
	}
	items, err := objstore.IndexItems(ctx, s.Obj(), indexPartition("message/id", jid, id), objstore.KeyPredicate{}, 1)
	if err != nil || len(items) == 0 {
		return objstore.Item{}, false, err
	}
	return items[0], true, nil
}

// MessageByID resolves own/status IDs before platform IDs within one chat.
// Platform IDs are not globally unique; the chat key provides containment.
func (s *Store) MessageByID(chatJID, id string) (core.Message, bool) {
	if chatJID == "" || id == "" {
		return core.Message{}, false
	}
	ctx := context.Background()
	find := func(keys [][2]string) (core.Message, bool) {
		var first objstore.Item
		for _, key := range keys {
			items, err := objstore.IndexItems(ctx, s.Obj(), indexPartition("message/"+key[0], chatJID, key[1]), objstore.KeyPredicate{}, 1)
			if err != nil {
				return core.Message{}, false
			}
			if len(items) > 0 && (first.Key.Sort == "" || items[0].Key.Sort < first.Key.Sort) {
				first = items[0]
			}
		}
		return messageFrom(first), first.Key.Sort != ""
	}
	if m, ok := find([][2]string{{"id", id}, {"send", id}}); ok {
		return m, true
	}
	keys := [][2]string{{"platform", id}}
	if bare := strings.TrimPrefix(id, chatJID+"/"); bare != id {
		keys = append(keys, [2]string{"platform", bare})
	}
	return find(keys)
}

// TopicByMessageID answers the topic of one message, so a reply to a threaded
// row forks lineage from the parent's topic rather than from the main one.
func (s *Store) TopicByMessageID(id, jid string) string {
	it, ok, err := s.messageAt(context.Background(), jid, id)
	if err != nil || !ok {
		return ""
	}
	return it.Attrs[attrMsgTopic]
}

// MessageTimestampByID answers when one message of a chat was appended.
func (s *Store) MessageTimestampByID(id, jid string) (time.Time, bool) {
	it, ok, err := s.messageAt(context.Background(), jid, id)
	if err != nil || !ok {
		return time.Time{}, false
	}
	return CursorInstant(it.Key.Sort)
}

// RoutedToByMessageID answers the folder one message of a chat was routed to,
// so a reply to a bot row goes back to the child that authored it. Chat-scoped:
// a reply names a message in the chat it is sent to, so the parent is in this
// partition by construction (MessageByID says what an unscoped read costs).
func (s *Store) RoutedToByMessageID(chatJID, id string) string {
	m, ok := s.MessageByID(chatJID, id)
	if !ok {
		return ""
	}
	return m.RoutedTo
}

// MarkMessagesErrored flags a failed run's trigger rows for inspection and cleanup.
func (s *Store) MarkMessagesErrored(ctx context.Context, msgs []core.Message) error {
	writes := make([]objstore.Write, 0, len(msgs))
	for _, m := range msgs {
		key, err := messageKeyOf(m)
		if err != nil {
			return err
		}
		writes = append(writes, objstore.Write{
			Op: objstore.Update, Entity: Messages, Key: key,
			Attrs: map[string]string{attrMsgErrored: flagSet},
		})
	}
	if len(writes) == 0 {
		return nil
	}
	_, err := s.applyInChunks(ctx, "flag messages errored", writes)
	return err
}

func (s *Store) erroredItems(ctx context.Context, chatJID string) ([]objstore.Item, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: Messages, Partition: chatJID,
		Where: []objstore.Cmp{{Attr: attrMsgErrored, Op: objstore.Present}},
	})
	if err != nil {
		return nil, fmt.Errorf("read %s's errored messages: %w", chatJID, err)
	}
	return items, nil
}

// ClearErrored un-flags a chat's errored rows so the dispatch loop feeds them
// again: the operator's "retry this chat". It answers how many rows moved, so
// a caller can refuse to report success on zero. An entity has no predicate
// update, so the rows are read and then written one each.
func (s *Store) ClearErrored(ctx context.Context, chatJID string) (int64, error) {
	items, err := s.erroredItems(ctx, chatJID)
	if err != nil {
		return 0, err
	}
	writes := make([]objstore.Write, 0, len(items))
	for _, it := range items {
		writes = append(writes, objstore.Write{
			Op: objstore.Update, Entity: Messages, Key: it.Key,
			Remove: []string{attrMsgErrored},
		})
	}
	if len(writes) == 0 {
		return 0, nil
	}
	n, err := s.applyInChunks(ctx, "clear "+chatJID+"'s errored messages", writes)
	return int64(n), err
}

// DeleteErroredMessages drops a chat's errored rows and the index entries that
// point at them, so the next inbound starts the chat from a clean batch. It
// answers the positions it deleted.
func (s *Store) DeleteErroredMessages(ctx context.Context, chatJID string) ([]string, error) {
	items, err := s.erroredItems(ctx, chatJID)
	if err != nil {
		return nil, err
	}
	var writes []objstore.Write
	gone := make([]string, 0, len(items))
	for _, it := range items {
		writes = append(writes, objstore.Write{Op: objstore.Delete, Entity: Messages, Key: it.Key})
		writes = append(writes, indexDeletes(it)...)
		gone = append(gone, it.Key.Sort)
	}
	if len(writes) == 0 {
		return nil, nil
	}
	if _, err := s.applyInChunks(ctx, "delete "+chatJID+"'s errored messages", writes); err != nil {
		return nil, err
	}
	return gone, nil
}

// TurnFrames answers the bot rows one turn stamped, oldest first, paged by the
// message a caller last saw: the key IS the (timestamp, id) comparison. An
// anchor this chat does not hold feeds from the start. chatJID binds the turn
// to its chat: a turn id alone is guessable and is not proof of ownership, so
// containment is the partition rather than a check in each caller.
func (s *Store) TurnFrames(chatJID, turnID, afterID string, limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	if chatJID == "" {
		return nil, nil
	}
	ctx := context.Background()
	key := objstore.KeyPredicate{}
	if afterID != "" {
		if it, ok, err := s.messageAt(ctx, chatJID, afterID); err == nil && ok {
			key = objstore.KeyPredicate{Op: objstore.GtKey, Value: it.Key.Sort}
		}
	}
	items, err := objstore.QueryIndex(ctx, s.Obj(), objstore.Query{Partition: indexPartition("message/reply", chatJID, turnID), Key: key, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("read turn %s's frames in %s: %w", turnID, chatJID, err)
	}
	return messagesFrom(items), nil
}

// TurnHasBotReply accepts sent rows and router-owned pending deliveries.
// Failed attempts and interim status rows cannot satisfy the turn's reply.
func (s *Store) TurnHasBotReply(chatJID, turnID string) bool {
	ctx := context.Background()
	items, err := objstore.IndexItems(ctx, s.Obj(), indexPartition("message/reply", chatJID, turnID), objstore.KeyPredicate{}, 0)
	if err != nil {
		return false
	}
	for _, item := range items {
		_, failed, err := s.itemAt(ctx, MessageDelivery, deliveryKey(core.MessageStatusFailed, item.Key))
		if err != nil {
			return false
		}
		if !failed {
			return true
		}
	}
	return false
}

// verbStatus is the verb of a turn's progress row (routd/turn_status.go).
const verbStatus = "status"

// LastStatusRow includes undelivered status rows, preventing duplicate sends.
func (s *Store) LastStatusRow(chatJID, turnID string) (core.Message, bool) {
	items, err := objstore.QueryIndex(context.Background(), s.Obj(), objstore.Query{Partition: indexPartition("message/status", chatJID, turnID), Descending: true, Limit: 1})
	if err != nil || len(items) == 0 {
		return core.Message{}, false
	}
	return messageFrom(items[0]), true
}

// SetMessageContent rewrites the content of a message the caller holds, and
// the feed preview cut from it, in one batch: a row that says one thing while
// its preview says another is two answers to "what was sent". A message
// nobody appended is refused.
func (s *Store) SetMessageContent(m core.Message, content string) error {
	key, err := messageKeyOf(m)
	if err != nil {
		return err
	}
	err = s.WriteEntities(context.Background(), nil,
		objstore.Write{
			Op: objstore.Update, Entity: Messages, Key: key,
			Attrs: map[string]string{attrMsgContent: content},
		},
		objstore.Write{
			Op: objstore.Update, Entity: MessageActivity, Key: activityKey(key),
			Attrs: map[string]string{attrActPreview: truncateRunes(content, activityPreviewChars)},
		})
	if err != nil {
		return fmt.Errorf("rewrite %s: %w", m.ID, err)
	}
	return nil
}

func (s *Store) newestMessageKey(ctx context.Context, jid string) (string, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: Messages, Partition: jid, Descending: true, Limit: 1, Project: []string{},
	})
	if err != nil {
		return "", fmt.Errorf("newest message in %s: %w", jid, err)
	}
	if len(items) == 0 {
		return "", nil
	}
	return items[0].Key.Sort, nil
}

// LatestSource answers which adapter delivered the newest sourced inbound row
// of a chat, so the Deliverer sends an outbound back the way the conversation
// came in. Empty when the chat has none.
func (s *Store) LatestSource(ctx context.Context, jid string) string {
	items, err := objstore.QueryIndex(ctx, s.Obj(), objstore.Query{Partition: indexPartition("message/source", jid), Descending: true, Limit: 1})
	if err != nil || len(items) == 0 {
		return ""
	}
	return items[0].Attrs[attrMsgSource]
}

// CountMessages answers how many messages every chat holds.
func (s *Store) CountMessages(ctx context.Context) (int, error) {
	jids, err := s.ChatJIDs(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, jid := range jids {
		items, err := s.Obj().Query(ctx, objstore.Query{
			Entity: Messages, Partition: jid, Project: []string{},
		})
		if err != nil {
			return 0, fmt.Errorf("count %s's messages: %w", jid, err)
		}
		n += len(items)
	}
	return n, nil
}

// ChatActivity answers how many inbound rows a chat holds and when its newest
// row of any kind landed: the two numbers an errored-chat listing shows beside
// each chat.
func (s *Store) ChatActivity(ctx context.Context, jid string) (int, time.Time, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: Messages, Partition: jid, Project: []string{attrMsgFromMe},
	})
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("read %s's activity: %w", jid, err)
	}
	inbound := 0
	for _, it := range items {
		if it.Attrs[attrMsgFromMe] != flagSet {
			inbound++
		}
	}
	var last time.Time
	if len(items) > 0 {
		ts, _, _ := MsgCoord(items[len(items)-1].Key.Sort)
		last, _ = time.Parse(time.RFC3339Nano, ts)
	}
	return inbound, last, nil
}

// InboundChatSummary answers every chat's inbound human traffic: how many rows,
// and the first and last instant. It is the held-set page's candidate list, and
// it walks the partition list, `chats` (136 items on krons).
func (s *Store) InboundChatSummary(ctx context.Context) ([]ChatSummary, error) {
	jids, err := s.ChatJIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ChatSummary, 0, len(jids))
	for _, jid := range jids {
		items, err := s.Obj().Query(ctx, objstore.Query{
			Entity: Messages, Partition: jid,
			Where: []objstore.Cmp{
				{Attr: attrMsgFromMe, Op: objstore.Absent},
				{Attr: attrMsgBot, Op: objstore.Absent},
			},
			Project: []string{},
		})
		if err != nil {
			return nil, fmt.Errorf("read %s's inbound rows: %w", jid, err)
		}
		if len(items) == 0 {
			continue
		}
		c := ChatSummary{ChatJID: jid, Count: len(items)}
		first, _, _ := MsgCoord(items[0].Key.Sort)
		last, _, _ := MsgCoord(items[len(items)-1].Key.Sort)
		c.FirstAt, _ = time.Parse(time.RFC3339Nano, first)
		c.LastAt, _ = time.Parse(time.RFC3339Nano, last)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	return out, nil
}

// ChatSummary is one chat's inbound traffic.
type ChatSummary struct {
	ChatJID string
	Count   int
	FirstAt time.Time
	LastAt  time.Time
}

func (s *Store) lastMessageWhere(ctx context.Context, jid, what string,
	where []objstore.Cmp) (core.Message, bool, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: Messages, Partition: jid,
		Where: where, Descending: true, Limit: 1,
	})
	if err != nil {
		return core.Message{}, false, fmt.Errorf("read %s's newest %s row: %w", jid, what, err)
	}
	if len(items) == 0 {
		return core.Message{}, false, nil
	}
	return messageFrom(items[0]), true, nil
}

func inboundWhere() []objstore.Cmp {
	return []objstore.Cmp{
		{Attr: attrMsgFromMe, Op: objstore.Absent},
		{Attr: attrMsgBot, Op: objstore.Absent},
	}
}

// LastInboundMessage answers a chat's newest inbound human row: the message the
// loop resolved last, and the one a held-set reader asks resolve about again.
func (s *Store) LastInboundMessage(ctx context.Context, jid string) (core.Message, bool, error) {
	return s.lastMessageWhere(ctx, jid, "inbound", inboundWhere())
}

func (s *Store) HasInboundSender(ctx context.Context, jid, sender string) (bool, error) {
	where := append(inboundWhere(), objstore.Cmp{
		Attr: attrMsgSender, Op: objstore.Eq, Value: sender,
	})
	_, found, err := s.lastMessageWhere(ctx, jid, "inbound sender", where)
	return found, err
}

// LastHumanMessage answers a chat's newest row a PERSON wrote: inbound, and
// from none of the senders arizuko writes on its own behalf. Narrower than
// LastInboundMessage on purpose: the held set asks which message the loop
// resolved, and a `system` auto-migrate prompt is one; the answering read asks
// who is waiting, and that prompt is arizuko waiting on itself.
func (s *Store) LastHumanMessage(ctx context.Context, jid string) (core.Message, bool, error) {
	where := inboundWhere()
	for _, sender := range SyntheticSenders {
		where = append(where, objstore.Cmp{Attr: attrMsgSender, Op: objstore.Ne, Value: sender})
	}
	return s.lastMessageWhere(ctx, jid, "human", where)
}

// LastBotMessage answers a chat's newest row the agent wrote: the reply a
// waiting person is waiting for. Absent means this chat has never been
// answered, a different fact from an answer that arrived before the question.
func (s *Store) LastBotMessage(ctx context.Context, jid string) (core.Message, bool, error) {
	return s.lastMessageWhere(ctx, jid, "bot",
		[]objstore.Cmp{
			{Attr: attrMsgBot, Op: objstore.Present},
			{Attr: attrMsgVerb, Op: objstore.Ne, Value: verbStatus},
		})
}
