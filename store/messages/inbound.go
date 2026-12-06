package messages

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

const (
	attrInboundBody       = "body"
	attrInboundReceivedAt = "received_at"
)

// InboundRow is one message routd has accepted and not yet appended. Body is
// the accepted request as the caller rendered it; this package does not read it.
type InboundRow struct {
	ChatJID    string
	ID         string
	ReceivedAt time.Time
	Body       string
}

func inboundKey(chatJID, id string) (objstore.Key, error) {
	if chatJID == "" || id == "" {
		return objstore.Key{}, fmt.Errorf("inbound row carries no chat or no id, and the two are its coordinate")
	}
	return schema.RoutdKey("inbound row", "chat_jid,id", chatJID, id)
}

// PutInbound stores an accepted message in ONE write and answers false when
// the same chat already holds an unappended row with this id.
func PutInbound(ctx context.Context, s *store.Store, row InboundRow) (bool, error) {
	key, err := inboundKey(row.ChatJID, row.ID)
	if err != nil {
		return false, err
	}
	return s.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Put, Entity: schema.Inbound, Key: key,
		Attrs: map[string]string{
			attrInboundBody:       row.Body,
			attrInboundReceivedAt: core.TS(row.ReceivedAt),
		},
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	})
}

// InboundRows answers one chat's accepted rows in the order routd received
// them, or every chat's when chatJID is empty.
func InboundRows(ctx context.Context, s *store.Store, chatJID string) ([]InboundRow, error) {
	q := objstore.Query{Entity: schema.Inbound, Partition: schema.OwnerRoutd}
	if chatJID != "" {
		q.Key = objstore.KeyPredicate{Op: objstore.PrefixKey, Value: chatJID, Sep: schema.KeySep}
	}
	items, err := s.Obj().Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read the accepted messages of %q: %w", chatJID, err)
	}
	rows := make([]InboundRow, 0, len(items))
	for _, it := range items {
		jid, id, ok := strings.Cut(it.Key.Sort, schema.KeySep)
		if !ok {
			return nil, fmt.Errorf("inbound row %q is not a chat and an id", it.Key.Sort)
		}
		at, err := time.Parse(time.RFC3339Nano, it.Attrs[attrInboundReceivedAt])
		if err != nil {
			return nil, fmt.Errorf("inbound row %s in %s: %w", id, jid, err)
		}
		rows = append(rows, InboundRow{ChatJID: jid, ID: id, ReceivedAt: at, Body: it.Attrs[attrInboundBody]})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ReceivedAt.Before(rows[j].ReceivedAt) })
	return rows, nil
}

// InboundChats answers the chats that hold an accepted message, each once.
// The partition holds only unappended rows, so the read is the size of the
// backlog and empty when the workers are current.
func InboundChats(ctx context.Context, s *store.Store) ([]string, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.Inbound, Partition: schema.OwnerRoutd, Project: []string{}})
	if err != nil {
		return nil, fmt.Errorf("read the chats with accepted messages: %w", err)
	}
	var chats []string
	for _, it := range items {
		jid, _, ok := strings.Cut(it.Key.Sort, schema.KeySep)
		if !ok {
			return nil, fmt.Errorf("inbound row %q is not a chat and an id", it.Key.Sort)
		}
		if len(chats) == 0 || chats[len(chats)-1] != jid {
			chats = append(chats, jid)
		}
	}
	return chats, nil
}

func inboundDelete(chatJID, id string) (objstore.Write, error) {
	key, err := inboundKey(chatJID, id)
	return objstore.Write{Op: objstore.Delete, Entity: schema.Inbound, Key: key}, err
}

func settleInbound(ctx context.Context, s *store.Store, options MessageOptions) error {
	if options.inbound == nil {
		return nil
	}
	return s.WriteEntities(ctx, nil, *options.inbound)
}

// DropInbound removes an accepted row that produced no message.
func DropInbound(ctx context.Context, s *store.Store, chatJID, id string) error {
	drop, err := inboundDelete(chatJID, id)
	if err != nil {
		return err
	}
	return s.WriteEntities(ctx, nil, drop)
}

// AppendInbound appends the message an accepted row became and removes the
// row in the same batch. The row leaves alone when the id is already stored.
// isGroup is the chat classification the sender stated, nil when it stated
// none. routes is the route table the caller read for this pass.
func AppendInbound(ctx context.Context, s *store.Store, m core.Message, isGroup *bool, routes []core.Route) error {
	drop, err := inboundDelete(m.ChatJID, m.ID)
	if err != nil {
		return err
	}
	_, err = AppendMessageWith(ctx, s, m, core.MessageStatusSent, MessageOptions{inbound: &drop, isGroup: isGroup, routes: routes, hasRoutes: true})
	return err
}
