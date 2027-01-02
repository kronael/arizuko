package messages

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
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
)

// The attributes a message item carries. The chat, the instant and the id are
// the coordinate and are not among them.
const (
	AttrMsgSender        = "sender"
	attrMsgSenderName    = "sender_name"
	AttrMsgContent       = "content"
	AttrMsgFromMe        = "is_from_me"
	attrMsgForwardedFrom = "forwarded_from"
	attrMsgReplyToID     = "reply_to_id"
	attrMsgReplyToText   = "reply_to_text"
	attrMsgReplyToSender = "reply_to_sender"
	attrMsgReplyToThread = "reply_to_thread"
	attrMsgTopic         = "topic"
	attrMsgTitle         = "title"
	AttrMsgRoutedTo      = "routed_to"
	AttrMsgAttachments   = "attachments"
	AttrMsgObserved      = "is_observed"
	attrMsgChatName      = "chat_name"
	attrMsgErrored       = "errored"
	attrMsgLinkContext   = "link_context"
	attrMsgHops          = "hops"
)

// MessageCursor is the position a consumer records after it has taken a
// message: the message's own key.
func MessageCursor(m core.Message) string { return schema.MsgStamp(core.TS(m.Timestamp), m.ID) }

// CursorInstant reads the instant out of a cursor, for the readers that ask
// when rather than where.
func CursorInstant(cursor string) (time.Time, bool) {
	ts, _, ok := schema.MsgCoord(cursor)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	return t, err == nil
}

func msgStampPast(t time.Time) string { return core.TS(t) + string(schema.KeySep[0]+1) }

// MessageKey is the coordinate of one message, built from the values a caller
// holds rather than from an id alone; every caller in the tree holds the chat
// too.
func MessageKey(chatJID, ts, id string) (objstore.Key, error) {
	if chatJID == "" {
		return objstore.Key{}, fmt.Errorf("message %q carries no chat, which is its "+
			"partition", id)
	}
	if len(ts) != schema.TsWidth {
		return objstore.Key{}, fmt.Errorf("message %q carries the instant %q, which is %d "+
			"bytes and a position's instant is %d; the chat is read in time order, so a short "+
			"one sorts into the wrong place instead of failing (BUGS L97)", id, ts, len(ts), schema.TsWidth)
	}
	if id == "" {
		return objstore.Key{}, fmt.Errorf("message at %s carries no id, and the id is what "+
			"keeps two messages of one instant apart", ts)
	}
	if strings.Contains(id, schema.KeySep) {
		return objstore.Key{}, fmt.Errorf("message id %q carries the separator that divides "+
			"the two halves of its position", id)
	}
	return objstore.Key{Partition: chatJID, Sort: schema.MsgStamp(ts, id)}, nil
}

func MessageKeyOf(m core.Message) (objstore.Key, error) {
	return MessageKey(m.ChatJID, core.TS(m.Timestamp), m.ID)
}

func MessageAttrs(m core.Message) map[string]string {
	attrs := map[string]string{}
	schema.SetAttr(attrs, "status_send_key", m.StatusSendKey)
	schema.SetAttr(attrs, "status_phase", m.StatusPhase)
	if m.StatusRevision > 0 {
		attrs["status_revision"] = strconv.Itoa(m.StatusRevision)
	}
	if m.Hops > 0 {
		attrs[attrMsgHops] = strconv.Itoa(m.Hops)
	}
	schema.SetAttr(attrs, AttrMsgSender, m.Sender)
	schema.SetAttr(attrs, attrMsgSenderName, m.Name)
	schema.SetAttr(attrs, AttrMsgContent, m.Content)
	schema.SetAttr(attrs, attrMsgForwardedFrom, m.ForwardedFrom)
	schema.SetAttr(attrs, attrMsgReplyToID, m.ReplyToID)
	schema.SetAttr(attrs, attrMsgReplyToText, m.ReplyToText)
	schema.SetAttr(attrs, attrMsgReplyToSender, m.ReplyToSender)
	schema.SetAttr(attrs, attrMsgReplyToThread, m.ReplyToThread)
	schema.SetAttr(attrs, attrMsgTopic, m.Topic)
	schema.SetAttr(attrs, attrMsgTitle, m.Title)
	schema.SetAttr(attrs, AttrMsgRoutedTo, m.RoutedTo)
	schema.SetAttr(attrs, schema.AttrMsgVerb, defaultVerb(m.Verb))
	schema.SetAttr(attrs, AttrMsgAttachments, m.Attachments)
	schema.SetAttr(attrs, schema.AttrMsgSource, m.Source)
	schema.SetAttr(attrs, schema.AttrMsgTurnID, m.TurnID)
	schema.SetAttr(attrs, attrMsgChatName, m.ChatName)
	schema.SetAttr(attrs, attrMsgLinkContext, m.LinkContext)
	schema.SetAttr(attrs, schema.AttrMsgPlatformID, m.PlatformID)
	SetFlag(attrs, AttrMsgFromMe, m.FromMe)
	SetFlag(attrs, schema.AttrMsgBot, m.BotMsg)
	SetFlag(attrs, attrMsgErrored, m.Errored)
	return attrs
}

func MessageFrom(it objstore.Item) core.Message {
	ts, id, _ := schema.MsgCoord(it.Key.Sort)
	m := core.Message{
		ID:            id,
		StatusPhase:   it.Attrs["status_phase"],
		StatusSendKey: it.Attrs["status_send_key"],
		ChatJID:       it.Key.Partition,
		Sender:        it.Attrs[AttrMsgSender],
		Name:          it.Attrs[attrMsgSenderName],
		Content:       it.Attrs[AttrMsgContent],
		ForwardedFrom: it.Attrs[attrMsgForwardedFrom],
		ReplyToID:     it.Attrs[attrMsgReplyToID],
		ReplyToText:   it.Attrs[attrMsgReplyToText],
		ReplyToSender: it.Attrs[attrMsgReplyToSender],
		ReplyToThread: it.Attrs[attrMsgReplyToThread],
		Topic:         it.Attrs[attrMsgTopic],
		Title:         it.Attrs[attrMsgTitle],
		RoutedTo:      it.Attrs[AttrMsgRoutedTo],
		Verb:          it.Attrs[schema.AttrMsgVerb],
		Attachments:   it.Attrs[AttrMsgAttachments],
		Source:        it.Attrs[schema.AttrMsgSource],
		TurnID:        it.Attrs[schema.AttrMsgTurnID],
		ChatName:      it.Attrs[attrMsgChatName],
		LinkContext:   it.Attrs[attrMsgLinkContext],
		PlatformID:    it.Attrs[schema.AttrMsgPlatformID],
		FromMe:        it.Attrs[AttrMsgFromMe] == schema.FlagSet,
		BotMsg:        it.Attrs[schema.AttrMsgBot] == schema.FlagSet,
		Errored:       it.Attrs[attrMsgErrored] == schema.FlagSet,
	}
	m.StatusRevision, _ = strconv.Atoi(it.Attrs["status_revision"])
	m.Hops, _ = strconv.Atoi(it.Attrs[attrMsgHops])
	m.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
	return m
}

func messagesFrom(items []objstore.Item) []core.Message {
	out := make([]core.Message, 0, len(items))
	for _, it := range items {
		out = append(out, MessageFrom(it))
	}
	return out
}

func SetFlag(attrs map[string]string, name string, on bool) {
	if on {
		attrs[name] = schema.FlagSet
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
func PutMessage(s *store.Store, m core.Message) error {
	_, err := AppendMessage(s, m)
	return err
}

// AppendMessage is PutMessage answering the row AS STORED: appendInstant moves
// the instant when the caller's own would bury the row, and a caller that
// addresses the row afterwards has to hold the one the append took.
func AppendMessage(s *store.Store, m core.Message) (core.Message, error) {
	return AppendMessageWith(context.Background(), s, m, core.MessageStatusSent, MessageOptions{})
}

type MessageOptions struct {
	Exact    bool
	Delivery map[string]string
	Also     []objstore.Write
	// inbound removes the accepted row this append consumes: with the batch,
	// and alone when the id is already stored.
	inbound *objstore.Write
	// isGroup is the chat classification the sender stated.
	isGroup *bool
	// routes is the route table; the caller read it when hasRoutes is set.
	routes    []core.Route
	hasRoutes bool
}

func AppendMessageWith(ctx context.Context, s *store.Store, m core.Message, status string, options MessageOptions) (core.Message, error) {
	if !m.BotMsg && !options.hasRoutes {
		routes, err := routes.RouteTable(s)
		if err != nil {
			return m, err
		}
		options.routes, options.hasRoutes = routes, true
	}
	for range 16 {
		stored, retry, err := appendMessage(ctx, s, m, status, options)
		if !retry {
			return stored, err
		}
	}
	return m, fmt.Errorf("append message %s: chat changed during every attempt", m.ID)
}

func appendMessage(ctx context.Context, s *store.Store, m core.Message, status string, options MessageOptions) (core.Message, bool, error) {
	if m.Timestamp.IsZero() {
		return m, false, fmt.Errorf("message %s in %s carries no instant, and the instant is half its "+
			"position", m.ID, m.ChatJID)
	}
	if !options.Exact {
		if existing, ok, err := MessageAt(ctx, s, m.ChatJID, m.ID); err != nil {
			return m, false, err
		} else if ok {
			return MessageFrom(existing), false, settleInbound(ctx, s, options)
		}
	}
	chat, chatExists, err := chats.ChatItem(ctx, s, m.ChatJID)
	if err != nil {
		return m, false, err
	}
	nativeTopic := m.Topic
	checkpoint := m.BotMsg && m.Sender == SystemSender && strings.HasPrefix(m.ID, core.CheckpointPrefix)
	if m.Topic == "" && !checkpoint {
		m.Topic = chat.Attrs[schema.AttrChatStickyTopic]
	}
	if !m.BotMsg {
		probe := m
		probe.Topic = nativeTopic
		if target := router.ResolveRouteTarget(probe, options.routes); target.HasTopic {
			m.Topic = target.Topic
		}
	}
	chatKey, err := chats.ChatKey(m.ChatJID)
	if err != nil {
		return m, false, err
	}
	if !options.Exact {
		m.Timestamp, err = appendInstant(ctx, s, m)
		if err != nil {
			return m, false, err
		}
	}
	key, err := MessageKeyOf(m)
	if err != nil {
		return m, false, err
	}
	chatFlags := map[string]string{}
	if !m.BotMsg {
		chatFlags[schema.AttrChatInputLast] = key.Sort
		if chat.Attrs[schema.AttrChatInputLast] <= chat.Attrs[schema.AttrChatAgentCursor] {
			chatFlags[schema.AttrChatInputFirst] = key.Sort
		}
	}
	var chatDrops []string
	if options.isGroup != nil && *options.isGroup != (chat.Attrs[chats.AttrChatIsGroup] == schema.FlagSet) {
		if *options.isGroup {
			chatFlags[chats.AttrChatIsGroup] = schema.FlagSet
		} else {
			chatDrops = []string{chats.AttrChatIsGroup}
		}
	}
	writes := []objstore.Write{{
		Op: objstore.Merge, Entity: schema.Chats, Key: chatKey, Attrs: chatFlags, Remove: chatDrops,
	}, {
		Op: objstore.Put, Entity: schema.Messages, Key: key, Attrs: MessageAttrs(m),
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}}
	if !m.BotMsg {
		writes[0].Op = objstore.Update
		writes[0].Cond = objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{tasks.AttrIs(objstore.IndexRevision, chat.Attrs[objstore.IndexRevision])}}
		if !chatExists {
			writes[0].Op = objstore.Put
			writes[0].Cond = objstore.Cond{Item: objstore.ItemAbsent}
		}
	}
	writes = append(writes, activityWrite(key, m))
	if w, ok := deliveryWrite(key, m, status, 0); ok {
		maps.Copy(w.Attrs, options.Delivery)
		if options.Delivery != nil && status == core.MessageStatusFailed {
			delete(w.Attrs, "next_attempt_at")
		}
		writes = append(writes, w)
	}
	writes = append(writes, options.Also...)
	if options.inbound != nil {
		writes = append(writes, *options.inbound)
	}
	folderWrite, routed, err := folderFeedWrite(key, m)
	if err != nil {
		return m, false, err
	}
	if routed {
		writes = append(writes, folderWrite)
	}
	committed, err := s.TryWriteEntities(ctx, nil, writes...)
	if err != nil || committed {
		return m, false, err
	}
	if existing, ok, err := MessageAt(ctx, s, m.ChatJID, m.ID); err != nil || ok {
		if err != nil {
			return m, false, err
		}
		return MessageFrom(existing), false, settleInbound(ctx, s, options)
	}
	current, exists, err := chats.ChatItem(ctx, s, m.ChatJID)
	if err != nil {
		return m, false, err
	}
	if exists != chatExists || current.Attrs[objstore.IndexRevision] != chat.Attrs[objstore.IndexRevision] {
		return m, true, nil
	}
	return m, false, schema.ErrRefused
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
func appendInstant(ctx context.Context, s *store.Store, m core.Message) (time.Time, error) {
	own := schema.MsgStamp(core.TS(m.Timestamp), m.ID)
	floor, err := s.NewestMessageKey(ctx, m.ChatJID)
	if err != nil {
		return time.Time{}, err
	}
	if floor == "" || own > floor {
		return m.Timestamp, nil
	}
	at, _, ok := schema.MsgCoord(floor)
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
	return PostGroupTopic(putMessage, folder, "", text, origin)
}

func PostGroupTopic(putMessage func(core.Message) error, folder, topic, text, origin string) (string, error) {
	id := core.MsgID(core.GroupMsgPrefix)
	err := putMessage(core.Message{
		ID: id, ChatJID: folder, Topic: topic, Sender: DelegateSender,
		Content: text, Timestamp: time.Now().UTC(), ForwardedFrom: origin,
	})
	return id, err
}

// PostGroupReply answers the folder whose send started a turn. The row stands at
// MaxHops, so the turn it starts can send to no folder.
func PostGroupReply(putMessage func(core.Message) error, folder, text, fromFolder string) (string, error) {
	id := core.MsgID(core.GroupMsgPrefix)
	err := putMessage(core.Message{
		ID: id, ChatJID: folder, Sender: fromFolder,
		Content: text, Timestamp: time.Now().UTC(), Hops: MaxHops,
	})
	return id, err
}

// NewMessagesForChat answers a chat's messages after its own watermark, oldest
// first: the poll loop's feed. The cursor is a whole message key and the read
// is `> cursor`. An empty cursor feeds the chat from the start.
func NewMessagesForChat(ctx context.Context, s *store.Store, jid, cursor string,
	limit int) ([]core.Message, error) {
	key := objstore.KeyPredicate{}
	if cursor != "" {
		key = objstore.KeyPredicate{Op: objstore.GtKey, Value: cursor}
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Messages, Partition: jid, Key: key, Limit: limit,
		Where: []objstore.Cmp{{Attr: schema.AttrMsgVerb, Op: objstore.Ne, Value: schema.VerbStatus}},
	})
	if err != nil {
		return nil, fmt.Errorf("read new messages in %s: %w", jid, err)
	}
	return messagesFrom(items), nil
}

// MessagesSince answers one chat's messages strictly after an instant, oldest
// first.
func MessagesSince(s *store.Store, jid string, since time.Time) ([]core.Message, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Messages, Partition: jid,
		Key: objstore.KeyPredicate{Op: objstore.GeKey, Value: msgStampPast(since)},
	})
	if err != nil {
		return nil, fmt.Errorf("read %s since %s: %w", jid, core.TS(since), err)
	}
	return messagesFrom(items), nil
}

// MessagesBefore answers one chat's messages older than an instant, oldest
// first: the page is read newest-first from the end and then reversed.
func MessagesBefore(s *store.Store, jid string, before time.Time, limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	if before.IsZero() {
		before = time.Now()
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Messages, Partition: jid,
		Key:        objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(before)},
		Descending: true, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read %s before %s: %w", jid, core.TS(before), err)
	}
	return Reversed(messagesFrom(items)), nil
}

// MessagesByThread answers one (chat, topic)'s messages older than an instant,
// NEWEST first: the order the web transcript pages backwards in.
func MessagesByThread(s *store.Store, jid, topic string, before time.Time,
	limit int) ([]core.Message, error) {
	if before.IsZero() {
		before = time.Now()
	}
	return messagesByThread(s, jid, topic, core.TS(before), limit)
}

// MessagesByThreadCursor is MessagesByThread from a message's own position
// (MessageCursor): the page starts at the row just before it, so messages that
// share the cursor's instant are neither repeated nor skipped.
func MessagesByThreadCursor(s *store.Store, jid, topic, cursor string,
	limit int) ([]core.Message, error) {
	return messagesByThread(s, jid, topic, cursor, limit)
}

func messagesByThread(s *store.Store, jid, topic, bound string,
	limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Messages, Partition: jid,
		Key:        objstore.KeyPredicate{Op: objstore.LtKey, Value: bound},
		Where:      []objstore.Cmp{{Attr: attrMsgTopic, Op: objstore.Eq, Value: topic}, {Attr: schema.AttrMsgVerb, Op: objstore.Ne, Value: schema.VerbStatus}},
		Descending: true, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read %s#%s before %s: %w", jid, topic, bound, err)
	}
	return messagesFrom(items), nil
}

// ThreadAfter reads the rows of a thread that stand after a message, oldest first.
// It reads no row older than that message.
func ThreadAfter(s *store.Store, topic string, starter core.Message) ([]core.Message, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Messages, Partition: starter.ChatJID,
		Key:   objstore.KeyPredicate{Op: objstore.GtKey, Value: MessageCursor(starter)},
		Where: []objstore.Cmp{{Attr: attrMsgTopic, Op: objstore.Eq, Value: topic}, {Attr: schema.AttrMsgVerb, Op: objstore.Ne, Value: schema.VerbStatus}},
	})
	if err != nil {
		return nil, fmt.Errorf("read %s#%s after its first message: %w", starter.ChatJID, topic, err)
	}
	return messagesFrom(items), nil
}

const activeProgressRows = 200

func ActiveProgress(s *store.Store, chatJID, topic, turnID string) ([]core.Message, error) {
	if chatJID == "" {
		return nil, nil
	}
	var items []objstore.Item
	var err error
	if turnID != "" {
		items, err = objstore.QueryIndex(context.Background(), s.Obj(), objstore.Query{Partition: schema.IndexPartition("message/status", chatJID, turnID), Descending: true})
	} else {
		items, err = s.Obj().Query(context.Background(), objstore.Query{Entity: schema.Messages, Partition: chatJID,
			Where: []objstore.Cmp{{Attr: schema.AttrMsgBot, Op: objstore.Present}, {Attr: schema.AttrMsgVerb, Op: objstore.Eq, Value: schema.VerbStatus}, {Attr: attrMsgTopic, Op: objstore.Eq, Value: topic}}, Descending: true, Limit: activeProgressRows})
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
		key, err := schema.TurnKey(msg.TurnID)
		if err != nil {
			return nil, err
		}
		item, ok, err := s.ItemAt(context.Background(), schema.TurnContexts, key)
		if err != nil {
			return nil, err
		}
		if ok && schema.IsActiveTurnState(item.Attrs[schema.AttrTurnState]) {
			out = append(out, msg)
		}
	}
	return out, nil
}

// BotRepliesSince answers the agent's outbound rows on a chat after an instant,
// oldest first, for `arizuko send`.
func BotRepliesSince(s *store.Store, jid string, since time.Time, limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	items, err := objstore.QueryIndex(context.Background(), s.Obj(), objstore.Query{Partition: schema.IndexPartition("message/bot", jid), Key: objstore.KeyPredicate{Op: objstore.GeKey, Value: msgStampPast(since)}, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("read %s's bot replies since %s: %w", jid, core.TS(since), err)
	}
	return messagesFrom(items), nil
}

func Reversed(msgs []core.Message) []core.Message {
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
// grouping is the reader's; a web chat is one chat, which bounds it. The senders
// name one person under every spelling their rows carry: only threads where a
// user row carries one of them are listed, before the cap. No senders lists
// every thread.
func Topics(s *store.Store, folder string, senders []string) ([]TopicSummary, error) {
	return TopicsOf(s, groupfolder.WebJID(folder), senders)
}

// TopicsOf is Topics for a chat named by its jid: a route-token link's chat
// need not be the folder's web chat.
func TopicsOf(s *store.Store, jid string, senders []string) ([]TopicSummary, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.Messages, Partition: jid,
		Where: []objstore.Cmp{{Attr: schema.AttrMsgVerb, Op: objstore.Ne, Value: schema.VerbStatus}},
	})
	if err != nil {
		return nil, fmt.Errorf("read %s's topics: %w", jid, err)
	}
	byTopic := map[string]*TopicSummary{}
	took := map[string]bool{}
	for _, it := range items {
		topic := it.Attrs[attrMsgTopic]
		if topic == "" {
			continue
		}
		t, seen := byTopic[topic]
		if !seen {
			t = &TopicSummary{ID: topic, Preview: it.Attrs[AttrMsgContent]}
			byTopic[topic] = t
		}
		t.MessageCount++
		if it.Attrs[schema.AttrMsgBot] == "" && slices.Contains(senders, it.Attrs[AttrMsgSender]) {
			took[topic] = true
		}
		if ts, _, ok := schema.MsgCoord(it.Key.Sort); ok {
			t.LastAt, _ = time.Parse(time.RFC3339Nano, ts)
		}
	}
	out := make([]TopicSummary, 0, len(byTopic))
	for id, t := range byTopic {
		if len(senders) > 0 && !took[id] {
			continue
		}
		t.Preview = TruncateRunes(t.Preview, topicPreviewChars)
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	if len(out) > maxTopics {
		out = out[:maxTopics]
	}
	return out, nil
}

func TruncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// MessageAt reads one message of a chat by its id. The id is the TAIL of the
// key, so this is a partition read with the id compared in the reader; the
// chat bounds it at 10,688 on krons.
func MessageAt(ctx context.Context, s *store.Store, jid, id string) (objstore.Item, bool, error) {
	if jid == "" || id == "" {
		return objstore.Item{}, false, nil
	}
	items, err := objstore.IndexItems(ctx, s.Obj(), schema.IndexPartition("message/id", jid, id), objstore.KeyPredicate{}, 1)
	if err != nil || len(items) == 0 {
		return objstore.Item{}, false, err
	}
	return items[0], true, nil
}

// MessageByID resolves own/status IDs before platform IDs within one chat.
// Platform IDs are not globally unique; the chat key provides containment.
func MessageByID(s *store.Store, chatJID, id string) (core.Message, bool) {
	if chatJID == "" || id == "" {
		return core.Message{}, false
	}
	ctx := context.Background()
	find := func(keys [][2]string) (core.Message, bool) {
		var first objstore.Item
		for _, key := range keys {
			items, err := objstore.IndexItems(ctx, s.Obj(), schema.IndexPartition("message/"+key[0], chatJID, key[1]), objstore.KeyPredicate{}, 1)
			if err != nil {
				return core.Message{}, false
			}
			if len(items) > 0 && (first.Key.Sort == "" || items[0].Key.Sort < first.Key.Sort) {
				first = items[0]
			}
		}
		return MessageFrom(first), first.Key.Sort != ""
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

// ThreadStarter answers the stored first message of a platform thread, whose id
// is the topic; Slack and Telegram store it as "<jid>/<id>".
func ThreadStarter(s *store.Store, chatJID, topic string) (core.Message, bool) {
	if m, ok := MessageByID(s, chatJID, topic); ok {
		return m, true
	}
	return MessageByID(s, chatJID, chatJID+"/"+topic)
}

// TopicByMessageID answers the topic of one message, so a reply to a threaded
// row forks lineage from the parent's topic rather than from the main one.
func TopicByMessageID(s *store.Store, id, jid string) string {
	it, ok, err := MessageAt(context.Background(), s, jid, id)
	if err != nil || !ok {
		return ""
	}
	return it.Attrs[attrMsgTopic]
}

// MessageTimestampByID answers when one message of a chat was appended.
func MessageTimestampByID(s *store.Store, id, jid string) (time.Time, bool) {
	it, ok, err := MessageAt(context.Background(), s, jid, id)
	if err != nil || !ok {
		return time.Time{}, false
	}
	return CursorInstant(it.Key.Sort)
}

// RoutedToByMessageID answers the folder one message of a chat was routed to,
// so a reply to a bot row goes back to the child that authored it. Chat-scoped:
// a reply names a message in the chat it is sent to, so the parent is in this
// partition by construction (MessageByID says what an unscoped read costs).
func RoutedToByMessageID(s *store.Store, chatJID, id string) string {
	m, ok := MessageByID(s, chatJID, id)
	if !ok {
		return ""
	}
	return m.RoutedTo
}

// MarkMessagesErrored flags a failed run's trigger rows for inspection and cleanup.
func MarkMessagesErrored(ctx context.Context, s *store.Store, msgs []core.Message) error {
	writes := make([]objstore.Write, 0, len(msgs))
	for _, m := range msgs {
		key, err := MessageKeyOf(m)
		if err != nil {
			return err
		}
		writes = append(writes, objstore.Write{
			Op: objstore.Update, Entity: schema.Messages, Key: key,
			Attrs: map[string]string{attrMsgErrored: schema.FlagSet},
		})
	}
	if len(writes) == 0 {
		return nil
	}
	_, err := s.ApplyInChunks(ctx, "flag messages errored", writes)
	return err
}

func ErroredItems(ctx context.Context, s *store.Store, chatJID string) ([]objstore.Item, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Messages, Partition: chatJID,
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
func ClearErrored(ctx context.Context, s *store.Store, chatJID string) (int64, error) {
	items, err := ErroredItems(ctx, s, chatJID)
	if err != nil {
		return 0, err
	}
	writes := make([]objstore.Write, 0, len(items))
	for _, it := range items {
		writes = append(writes, objstore.Write{
			Op: objstore.Update, Entity: schema.Messages, Key: it.Key,
			Remove: []string{attrMsgErrored},
		})
	}
	if len(writes) == 0 {
		return 0, nil
	}
	n, err := s.ApplyInChunks(ctx, "clear "+chatJID+"'s errored messages", writes)
	return int64(n), err
}

// TurnFrames answers the bot rows one turn stamped, oldest first, paged by the
// message a caller last saw: the key IS the (timestamp, id) comparison. An
// anchor this chat does not hold feeds from the start. chatJID binds the turn
// to its chat: a turn id alone is guessable and is not proof of ownership, so
// containment is the partition rather than a check in each caller.
func TurnFrames(s *store.Store, chatJID, turnID, afterID string, limit int) ([]core.Message, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	if chatJID == "" {
		return nil, nil
	}
	ctx := context.Background()
	key := objstore.KeyPredicate{}
	if afterID != "" {
		if it, ok, err := MessageAt(ctx, s, chatJID, afterID); err == nil && ok {
			key = objstore.KeyPredicate{Op: objstore.GtKey, Value: it.Key.Sort}
		}
	}
	items, err := objstore.QueryIndex(ctx, s.Obj(), objstore.Query{Partition: schema.IndexPartition("message/reply", chatJID, turnID), Key: key, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("read turn %s's frames in %s: %w", turnID, chatJID, err)
	}
	return messagesFrom(items), nil
}

// TurnHasBotReply accepts sent rows and router-owned pending deliveries.
// Failed attempts and interim status rows cannot satisfy the turn's reply.
func TurnHasBotReply(s *store.Store, chatJID, turnID string) bool {
	ctx := context.Background()
	pointers, err := s.Obj().Query(ctx, objstore.Query{Entity: objstore.IndexEntity,
		Partition: schema.IndexPartition("message/reply", chatJID, turnID)})
	if err != nil {
		return false
	}
	for _, pointer := range pointers {
		key := objstore.Key{Partition: pointer.Attrs["source_partition"], Sort: pointer.Attrs["source_sort"]}
		_, failed, err := s.ItemAt(ctx, schema.MessageDelivery, DeliveryKey(core.MessageStatusFailed, key))
		if err != nil {
			return false
		}
		if !failed {
			return true
		}
	}
	return false
}

// LastStatusRow includes undelivered status rows, preventing duplicate sends.
func LastStatusRow(s *store.Store, chatJID, turnID string) (core.Message, bool) {
	items, err := objstore.QueryIndex(context.Background(), s.Obj(), objstore.Query{Partition: schema.IndexPartition("message/status", chatJID, turnID), Descending: true, Limit: 1})
	if err != nil || len(items) == 0 {
		return core.Message{}, false
	}
	return MessageFrom(items[0]), true
}

// LatestSource answers which adapter delivered the newest sourced inbound row
// of a chat, so routd sends an outbound back the way the conversation
// came in. Empty when the chat has none.
func LatestSource(ctx context.Context, s *store.Store, jid string) string {
	items, err := objstore.QueryIndex(ctx, s.Obj(), objstore.Query{Partition: schema.IndexPartition("message/source", jid), Descending: true, Limit: 1})
	if err != nil || len(items) == 0 {
		return ""
	}
	return items[0].Attrs[schema.AttrMsgSource]
}

// ChatActivity answers how many inbound rows a chat holds and when its newest
// row of any kind landed: the two numbers an errored-chat listing shows beside
// each chat.
func ChatActivity(ctx context.Context, s *store.Store, jid string) (int, time.Time, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Messages, Partition: jid, Project: []string{AttrMsgFromMe},
	})
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("read %s's activity: %w", jid, err)
	}
	inbound := 0
	for _, it := range items {
		if it.Attrs[AttrMsgFromMe] != schema.FlagSet {
			inbound++
		}
	}
	var last time.Time
	if len(items) > 0 {
		ts, _, _ := schema.MsgCoord(items[len(items)-1].Key.Sort)
		last, _ = time.Parse(time.RFC3339Nano, ts)
	}
	return inbound, last, nil
}

// InboundChatSummary answers every chat's inbound human traffic: how many rows,
// and the first and last instant. It is the held-set page's candidate list, and
// it walks the partition list, `chats` (136 items on krons).
func InboundChatSummary(ctx context.Context, s *store.Store) ([]ChatSummary, error) {
	jids, err := s.ChatJIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ChatSummary, 0, len(jids))
	for _, jid := range jids {
		items, err := s.Obj().Query(ctx, objstore.Query{
			Entity: schema.Messages, Partition: jid,
			Where: []objstore.Cmp{
				{Attr: AttrMsgFromMe, Op: objstore.Absent},
				{Attr: schema.AttrMsgBot, Op: objstore.Absent},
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
		first, _, _ := schema.MsgCoord(items[0].Key.Sort)
		last, _, _ := schema.MsgCoord(items[len(items)-1].Key.Sort)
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

func lastMessageWhere(ctx context.Context, s *store.Store, jid, what string,
	where []objstore.Cmp) (core.Message, bool, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Messages, Partition: jid,
		Where: where, Descending: true, Limit: 1,
	})
	if err != nil {
		return core.Message{}, false, fmt.Errorf("read %s's newest %s row: %w", jid, what, err)
	}
	if len(items) == 0 {
		return core.Message{}, false, nil
	}
	return MessageFrom(items[0]), true, nil
}

func inboundWhere() []objstore.Cmp {
	return []objstore.Cmp{
		{Attr: AttrMsgFromMe, Op: objstore.Absent},
		{Attr: schema.AttrMsgBot, Op: objstore.Absent},
	}
}

// LastInboundMessage answers a chat's newest inbound human row: the message the
// loop resolved last, and the one a held-set reader asks resolve about again.
func LastInboundMessage(ctx context.Context, s *store.Store, jid string) (core.Message, bool, error) {
	return lastMessageWhere(ctx, s, jid, "inbound", inboundWhere())
}

func HasInboundSender(ctx context.Context, s *store.Store, jid, sender string) (bool, error) {
	where := append(inboundWhere(), objstore.Cmp{
		Attr: AttrMsgSender, Op: objstore.Eq, Value: sender,
	})
	_, found, err := lastMessageWhere(ctx, s, jid, "inbound sender", where)
	return found, err
}

// LastHumanMessage answers a chat's newest row a PERSON wrote: inbound, and
// from none of the senders arizuko writes on its own behalf. Narrower than
// LastInboundMessage on purpose: the held set asks which message the loop
// resolved, and a `system` auto-migrate prompt is one; the answering read asks
// who is waiting, and that prompt is arizuko waiting on itself.
func LastHumanMessage(ctx context.Context, s *store.Store, jid string) (core.Message, bool, error) {
	where := inboundWhere()
	for _, sender := range SyntheticSenders {
		where = append(where, objstore.Cmp{Attr: AttrMsgSender, Op: objstore.Ne, Value: sender})
	}
	return lastMessageWhere(ctx, s, jid, "human", where)
}

// LastBotMessage answers a chat's newest row the agent wrote: the reply a
// waiting person is waiting for. Absent means this chat has never been
// answered, a different fact from an answer that arrived before the question.
func LastBotMessage(ctx context.Context, s *store.Store, jid string) (core.Message, bool, error) {
	return lastMessageWhere(ctx, s, jid, "bot", []objstore.Cmp{
		{Attr: schema.AttrMsgBot, Op: objstore.Present},
		{Attr: schema.AttrMsgVerb, Op: objstore.Ne, Value: schema.VerbStatus},
	})
}

const (
	AttachmentFailures = "attachment_failures"
)

var AttachmentAttrs = []string{AttachmentFailures, schema.AttachmentRetryAt, schema.AttachmentState}

type AttachmentRetry struct {
	Message  core.Message
	Observed objstore.Item
	Failures int
	NextAt   time.Time
	State    string
}

func AttachmentRetryFrom(it objstore.Item) (AttachmentRetry, error) {
	result := AttachmentRetry{Message: MessageFrom(it), Observed: it}
	a := it.Attrs
	present := false
	for _, name := range AttachmentAttrs {
		_, ok := a[name]
		present = present || ok
	}
	if !present {
		return result, nil
	}
	n, err := strconv.Atoi(a[AttachmentFailures])
	if err != nil || n < 0 {
		return result, fmt.Errorf("invalid attachment retry metadata on %s/%s", it.Key.Partition, it.Key.Sort)
	}
	result.Failures, result.State = n, a[schema.AttachmentState]
	switch result.State {
	case "pending":
		result.NextAt, err = time.Parse(time.RFC3339Nano, a[schema.AttachmentRetryAt])
		if err != nil {
			return result, fmt.Errorf("invalid attachment retry deadline: %w", err)
		}
	case "failed":
		if _, ok := a[schema.AttachmentRetryAt]; ok {
			return result, fmt.Errorf("failed attachment has deadline")
		}
	default:
		return result, fmt.Errorf("invalid attachment retry state %q", result.State)
	}
	return result, nil
}

// activityWrite renders the feed entry every message takes. No condition: it
// rides the message's own create-if-absent.
func activityWrite(msgKey objstore.Key, m core.Message) objstore.Write {
	attrs := map[string]string{schema.AttrActChatJID: m.ChatJID}
	schema.SetAttr(attrs, schema.AttrActSender, m.Sender)
	schema.SetAttr(attrs, schema.AttrActSource, m.Source)
	schema.SetAttr(attrs, schema.AttrActVerb, defaultVerb(m.Verb))
	schema.SetAttr(attrs, schema.AttrActPreview, TruncateRunes(m.Content, schema.ActivityPreviewChars))
	SetFlag(attrs, schema.AttrActBot, m.BotMsg)
	return objstore.Write{
		Op: objstore.Put, Entity: schema.MessageActivity,
		Key:   objstore.Key{Partition: schema.ActivityPartition, Sort: msgKey.Sort},
		Attrs: attrs,
	}
}

func DeliveryKey(status string, msgKey objstore.Key) objstore.Key {
	return objstore.Key{Partition: status, Sort: msgKey.Sort}
}

func deliveryWrite(msgKey objstore.Key, m core.Message, status string,
	attempts int) (objstore.Write, bool) {
	if status == "" || status == core.MessageStatusSent {
		return objstore.Write{}, false
	}
	attrs := schema.StatusDeliveryAttrs(m)
	// Only a pending delivery is swept again; a stopped one carries no deadline
	// (BUGS L893).
	if status != core.MessageStatusPending {
		delete(attrs, "next_attempt_at")
	}
	if attempts > 0 {
		attrs[schema.AttrDelAttempts] = strconv.Itoa(attempts)
	}
	return objstore.Write{
		Op: objstore.Put, Entity: schema.MessageDelivery, Key: DeliveryKey(status, msgKey),
		Attrs: attrs,
	}, true
}

func ValidateDeliveryStatus(id, status string) error {
	switch status {
	case core.MessageStatusSent, core.MessageStatusPending, core.MessageStatusFailed:
		return nil
	default:
		return fmt.Errorf("outbound %s carries the delivery status %q, and the three a "+
			"sweep reads are %q, %q and %q", id, status, core.MessageStatusSent,
			core.MessageStatusPending, core.MessageStatusFailed)
	}
}

func DeliveryExpiry(it objstore.Item) (time.Time, error) {
	if value := it.Attrs["expires_at"]; value != "" {
		return time.Parse(time.RFC3339Nano, value)
	}
	return time.Time{}, nil
}

func folderFeedWrite(msgKey objstore.Key, m core.Message) (objstore.Write, bool, error) {
	if m.RoutedTo == "" {
		return objstore.Write{}, false, nil
	}
	key, err := schema.FolderFeedKey(m.RoutedTo, msgKey)
	if err != nil {
		return objstore.Write{}, false, err
	}
	attrs := map[string]string{schema.AttrFeedChatJID: m.ChatJID}
	schema.SetAttr(attrs, schema.AttrFeedSender, m.Sender)
	SetFlag(attrs, schema.AttrFeedBot, m.BotMsg)
	return objstore.Write{
		Op: objstore.Put, Entity: schema.MessageFolders, Key: key, Attrs: attrs,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}, true, nil
}

func MessageBehind(ctx context.Context, s *store.Store, it objstore.Item, chatAttr string) (core.Message, bool, error) {
	chatJID := it.Attrs[chatAttr]
	if chatJID == "" {
		return core.Message{}, false, fmt.Errorf("item %s/%s names no chat, so the message "+
			"it points at cannot be read", it.Key.Partition, it.Key.Sort)
	}
	found, ok, err := s.ItemAt(ctx, schema.Messages, objstore.Key{Partition: chatJID, Sort: it.Key.Sort})
	if err != nil || !ok {
		return core.Message{}, false, err
	}
	return MessageFrom(found), true, nil
}
