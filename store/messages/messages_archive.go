package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/schema"
)

// ArchiveMessageRow is the FULL shape of one archived message: every attribute,
// its coordinate, and the delivery status that is stored as the ABSENCE of a
// delivery item. The archive is a backup, not a filtered view.
type ArchiveMessageRow struct {
	ID            string `json:"id"`
	ChatJID       string `json:"chat_jid"`
	Sender        string `json:"sender"`
	SenderName    string `json:"sender_name,omitempty"`
	Content       string `json:"content"`
	Timestamp     string `json:"timestamp"`
	IsFromMe      bool   `json:"is_from_me"`
	IsBotMessage  bool   `json:"is_bot_message"`
	ForwardedFrom string `json:"forwarded_from,omitempty"`
	ReplyToID     string `json:"reply_to_id,omitempty"`
	ReplyToText   string `json:"reply_to_text,omitempty"`
	ReplyToSender string `json:"reply_to_sender,omitempty"`
	ReplyToThread string `json:"reply_to_thread,omitempty"`
	Topic         string `json:"topic,omitempty"`
	Title         string `json:"title,omitempty"`
	RoutedTo      string `json:"routed_to,omitempty"`
	Verb          string `json:"verb,omitempty"`
	Attachments   string `json:"attachments,omitempty"`
	Source        string `json:"source,omitempty"`
	IsObserved    bool   `json:"is_observed"`
	TurnID        string `json:"turn_id,omitempty"`
	Status        string `json:"status,omitempty"`
	PlatformID    string `json:"platform_id,omitempty"`
	ChatName      string `json:"chat_name,omitempty"`
	Errored       bool   `json:"errored"`
	LinkContext   string `json:"link_context,omitempty"`

	// DeliveryAttempts belongs to the delivery item, and it is what the
	// operator's dead-letter page reports: an archive that dropped it would
	// restore a queue whose every row claims never to have been tried.
	DeliveryAttempts int               `json:"delivery_attempts,omitempty"`
	Delivery         map[string]string `json:"delivery,omitempty"`
	AttachmentRetry  map[string]string `json:"attachment_retry,omitempty"`
}

var deliveryWorkAttrs = []string{"operation", "queued_at", "next_attempt_at", "expires_at", "last_error"}

// ReadMessageInstant parses a stored or archived timestamp into the instant a
// message position is built from. A NAIVE DATETIME IS READ AS UTC: two krons
// rows carry a hand-written `2026-04-02 12:38:47`, the choice is to read them
// or drop two messages, and the instance has always written UTC.
func ReadMessageInstant(raw string) (time.Time, error) {
	for _, layout := range schema.InstantLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not an instant a message position can be built "+
		"from, so the row has no place in its chat's order", raw)
}

const defaultImportBatch = 500

// UnorderableMessage names one archived row this import refused: its timestamp
// is not an instant, so it cannot be ordered against a cursor. The id and the
// value as the archive carried it are both reported, because fixing the
// archive by hand is the operator's way back in.
type UnorderableMessage struct {
	ID        string
	Timestamp string
}

type undelivered struct {
	status   string
	attempts int
	work     map[string]string
}

func undeliveredStatus(ctx context.Context, s *store.Store) (map[string]undelivered, error) {
	out := map[string]undelivered{}
	for _, status := range []string{core.MessageStatusPending, core.MessageStatusFailed} {
		items, err := s.Obj().Query(ctx, objstore.Query{
			Entity: schema.MessageDelivery, Partition: status,
		})
		if err != nil {
			return nil, fmt.Errorf("read the %s deliveries: %w", status, err)
		}
		for _, it := range items {
			n, err := schema.ParseCount(it.Attrs[schema.AttrDelAttempts])
			if err != nil {
				return nil, fmt.Errorf("%s's attempt count: %w", it.Key.Sort, err)
			}
			work := map[string]string{}
			for _, name := range deliveryWorkAttrs {
				schema.SetAttr(work, name, it.Attrs[name])
			}
			out[it.Key.Sort] = undelivered{status: status, attempts: n, work: work}
		}
	}
	return out, nil
}

// ExportMessagesJSONL streams every message to w as JSONL (repo convention:
// .jl), chat by chat and in position order inside each, so an unchanged
// database exports the same bytes twice. It answers the row count.
func ExportMessagesJSONL(ctx context.Context, s *store.Store, w io.Writer) (int, error) {
	status, err := undeliveredStatus(ctx, s)
	if err != nil {
		return 0, err
	}
	jids, err := s.ChatJIDs(ctx)
	if err != nil {
		return 0, err
	}
	enc := json.NewEncoder(w)
	n := 0
	for _, jid := range jids {
		items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Messages, Partition: jid})
		if err != nil {
			return n, fmt.Errorf("read %s's messages: %w", jid, err)
		}
		for _, it := range items {
			row := archiveRowFrom(it)
			if st, owed := status[it.Key.Sort]; owed {
				row.Status, row.DeliveryAttempts = st.status, st.attempts
				row.Delivery = st.work
			} else {
				row.Status = core.MessageStatusSent
			}
			if err := enc.Encode(row); err != nil {
				return n, fmt.Errorf("encode message %s: %w", row.ID, err)
			}
			n++
		}
	}
	return n, nil
}

func archiveRowFrom(it objstore.Item) ArchiveMessageRow {
	ts, id, _ := schema.MsgCoord(it.Key.Sort)
	retryAttrs := map[string]string{}
	for _, name := range AttachmentAttrs {
		if value, ok := it.Attrs[name]; ok {
			retryAttrs[name] = value
		}
	}
	return ArchiveMessageRow{
		AttachmentRetry: retryAttrs,
		ID:              id,
		ChatJID:         it.Key.Partition,
		Sender:          it.Attrs[AttrMsgSender],
		SenderName:      it.Attrs[attrMsgSenderName],
		Content:         it.Attrs[AttrMsgContent],
		Timestamp:       ts,
		IsFromMe:        it.Attrs[AttrMsgFromMe] == schema.FlagSet,
		IsBotMessage:    it.Attrs[schema.AttrMsgBot] == schema.FlagSet,
		ForwardedFrom:   it.Attrs[attrMsgForwardedFrom],
		ReplyToID:       it.Attrs[attrMsgReplyToID],
		ReplyToText:     it.Attrs[attrMsgReplyToText],
		ReplyToSender:   it.Attrs[attrMsgReplyToSender],
		ReplyToThread:   it.Attrs[attrMsgReplyToThread],
		Topic:           it.Attrs[attrMsgTopic],
		Title:           it.Attrs[attrMsgTitle],
		RoutedTo:        it.Attrs[AttrMsgRoutedTo],
		Verb:            it.Attrs[schema.AttrMsgVerb],
		Attachments:     it.Attrs[AttrMsgAttachments],
		Source:          it.Attrs[schema.AttrMsgSource],
		IsObserved:      it.Attrs[AttrMsgObserved] == schema.FlagSet,
		TurnID:          it.Attrs[schema.AttrMsgTurnID],
		PlatformID:      it.Attrs[schema.AttrMsgPlatformID],
		ChatName:        it.Attrs[attrMsgChatName],
		Errored:         it.Attrs[attrMsgErrored] == schema.FlagSet,
		LinkContext:     it.Attrs[attrMsgLinkContext],
	}
}

// ImportMessagesJSONL reads JSONL from r and appends every row, keyed on its
// own coordinate: an idempotent bulk append, not a rebuild (cmd/arizuko/README.md § Rows
// files and the dump). It answers the rows read, the chats touched (for the caller to
// derive agent_cursor from), and the rows it refused.
//
// EVERY TIMESTAMP IS RE-RENDERED THROUGH core.TS on the way in: an archive is
// the one place a foreign string reaches a message's position (BUGS L219,
// L97). A row whose timestamp is not an instant is REFUSED, never written, and
// returned per row: a restore is a sequence of committed phases over a
// streaming tar, so failing here can neither roll back the config already
// applied nor check the stream up front. Correcting a named row and re-running
// completes the archive without duplicates.
func ImportMessagesJSONL(ctx context.Context, s *store.Store, r io.Reader, batchSize int) (
	imported int, chatJIDs map[string]bool, refused []UnorderableMessage, err error) {
	if batchSize <= 0 {
		batchSize = defaultImportBatch
	}
	chatJIDs = map[string]bool{}
	dec := json.NewDecoder(r)
	var batch []ArchiveMessageRow
	for {
		var m ArchiveMessageRow
		derr := dec.Decode(&m)
		if errors.Is(derr, io.EOF) {
			break
		}
		if derr != nil {
			return imported, chatJIDs, refused, fmt.Errorf("decode message: %w", derr)
		}
		if m.Status != "" {
			if err := ValidateDeliveryStatus(m.ID, m.Status); err != nil {
				return imported, chatJIDs, refused, err
			}
		}
		batch = append(batch, m)
		chatJIDs[m.ChatJID] = true
		if len(batch) < batchSize {
			continue
		}
		n, bad, berr := importMessageBatch(ctx, s, batch)
		imported, refused = imported+n, append(refused, bad...)
		if berr != nil {
			return imported, chatJIDs, refused, berr
		}
		batch = batch[:0]
	}
	n, bad, berr := importMessageBatch(ctx, s, batch)
	imported, refused = imported+n, append(refused, bad...)
	return imported, chatJIDs, refused, berr
}

func importMessageBatch(ctx context.Context, s *store.Store, rows []ArchiveMessageRow) (
	int, []UnorderableMessage, error) {
	var refused []UnorderableMessage
	rendered := make([][]objstore.Write, 0, len(rows))
	touched := map[string]bool{}
	for _, m := range rows {
		writes, err := importedMessageWrites(m)
		if err != nil {
			if _, stampErr := ReadMessageInstant(m.Timestamp); stampErr != nil {
				refused = append(refused, UnorderableMessage{ID: m.ID, Timestamp: m.Timestamp})
				continue
			}
			return 0, refused, fmt.Errorf("import message %s: %w", m.ID, err)
		}
		rendered = append(rendered, writes)
		touched[m.ChatJID] = true
	}
	if len(rendered) == 0 {
		return 0, refused, nil
	}

	held, err := openChatsFor(ctx, s, touched)
	if err != nil {
		return 0, refused, err
	}
	staged := 0
	for _, writes := range rendered {
		key := writes[0].Key
		if held[key.Partition][key.Sort] {
			continue
		}
		committed, err := s.TryWriteEntities(ctx, nil, writes...)
		if err != nil {
			return staged, refused, fmt.Errorf("import message %s: %w", key.Sort, err)
		}
		if !committed {
			return staged, refused, fmt.Errorf("import message %s: %w", key.Sort, schema.ErrRefused)
		}
		held[key.Partition][key.Sort] = true
		staged++
	}
	return staged, refused, nil
}

func openChatsFor(ctx context.Context, s *store.Store, touched map[string]bool) (
	map[string]map[string]bool, error) {
	held := make(map[string]map[string]bool, len(touched))
	jids := make([]string, 0, len(touched))
	for jid := range touched {
		jids = append(jids, jid)
	}
	sort.Strings(jids)
	for _, jid := range jids {
		key, err := chats.ChatKey(jid)
		if err != nil {
			return nil, err
		}
		// A refusal is a chat that is already open; it must not take the
		// messages with it, so it rides its own batch.
		if _, err := s.TryWriteEntities(ctx, nil, objstore.Write{
			Op: objstore.Put, Entity: schema.Chats, Key: key, Attrs: map[string]string{},
			Cond: objstore.Cond{Item: objstore.ItemAbsent},
		}); err != nil {
			return nil, fmt.Errorf("open the chat %s: %w", jid, err)
		}
		items, err := s.Obj().Query(ctx, objstore.Query{
			Entity: schema.Messages, Partition: jid, Project: []string{},
		})
		if err != nil {
			return nil, fmt.Errorf("read %s's restored messages: %w", jid, err)
		}
		at := make(map[string]bool, len(items))
		for _, it := range items {
			at[it.Key.Sort] = true
		}
		held[jid] = at
	}
	return held, nil
}

func importedMessageWrites(m ArchiveMessageRow) ([]objstore.Write, error) {
	t, err := ReadMessageInstant(m.Timestamp)
	if err != nil {
		return nil, err
	}
	msg := core.Message{
		ID: m.ID, ChatJID: m.ChatJID, Sender: m.Sender, Name: m.SenderName,
		Content: m.Content, Timestamp: t, FromMe: m.IsFromMe, BotMsg: m.IsBotMessage,
		ForwardedFrom: m.ForwardedFrom, ReplyToID: m.ReplyToID, ReplyToText: m.ReplyToText,
		ReplyToSender: m.ReplyToSender, ReplyToThread: m.ReplyToThread, Topic: m.Topic, Title: m.Title, RoutedTo: m.RoutedTo, Verb: m.Verb,
		Attachments: m.Attachments, Source: m.Source, TurnID: m.TurnID,
		PlatformID: m.PlatformID, ChatName: m.ChatName, Errored: m.Errored,
		LinkContext: m.LinkContext,
	}
	key, err := MessageKeyOf(msg)
	if err != nil {
		return nil, err
	}
	attrs := MessageAttrs(msg)
	for _, name := range AttachmentAttrs {
		if value, ok := m.AttachmentRetry[name]; ok {
			attrs[name] = value
		}
	}
	if _, err := AttachmentRetryFrom(objstore.Item{Key: key, Attrs: attrs}); err != nil {
		return nil, err
	}
	SetFlag(attrs, AttrMsgObserved, m.IsObserved)
	writes := []objstore.Write{
		{Op: objstore.Put, Entity: schema.Messages, Key: key, Attrs: attrs,
			Cond: objstore.Cond{Item: objstore.ItemAbsent}},
		activityWrite(key, msg),
	}
	feed, counted, err := folderFeedWrite(key, msg)
	if err != nil {
		return nil, err
	}
	if counted {
		if m.IsObserved {
			feed.Attrs[schema.AttrFeedObserved] = schema.FlagSet
		}

		writes = append(writes, feed)
	}
	if w, owes := deliveryWrite(key, msg, m.Status, m.DeliveryAttempts); owes {
		for name, value := range m.Delivery {
			if !slices.Contains(deliveryWorkAttrs, name) {
				return nil, fmt.Errorf("unknown delivery work attribute %q", name)
			}
			schema.SetAttr(w.Attrs, name, value)
		}
		item := objstore.Item{Attrs: w.Attrs}
		if m.Status == core.MessageStatusPending || w.Attrs["next_attempt_at"] != "" {
			if _, err := schema.DeliveryDueAt(item); err != nil {
				return nil, fmt.Errorf("delivery next_attempt_at: %w", err)
			}
		}
		if _, err := DeliveryExpiry(item); err != nil {
			return nil, fmt.Errorf("delivery expires_at: %w", err)
		}
		if queued := w.Attrs["queued_at"]; queued != "" {
			if _, err := time.Parse(time.RFC3339Nano, queued); err != nil {
				return nil, fmt.Errorf("delivery queued_at: %w", err)
			}
		}
		writes = append(writes, w)
	}
	return writes, nil
}
