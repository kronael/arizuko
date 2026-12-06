package feeds

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
)

func ReadAttachmentRetry(ctx context.Context, s *store.Store, m core.Message) (messages.AttachmentRetry, bool, error) {
	it, found, err := messages.MessageAt(ctx, s, m.ChatJID, m.ID)
	if err != nil || !found {
		return messages.AttachmentRetry{}, found, err
	}
	result, err := messages.AttachmentRetryFrom(it)
	return result, true, err
}

func attachmentGuard(it objstore.Item) objstore.Cond {
	guard := objstore.Cond{Item: objstore.ItemPresent}
	for _, key := range []string{objstore.IndexRevision, messages.AttrMsgAttachments, messages.AttrMsgContent} {
		cmp := objstore.Cmp{Attr: key, Op: objstore.Absent}
		if value, ok := it.Attrs[key]; ok {
			cmp.Op, cmp.Value = objstore.Eq, value
		}
		guard.Where = append(guard.Where, cmp)
	}
	return guard
}

func DeferAttachments(ctx context.Context, s *store.Store, observed messages.AttachmentRetry, decision retry.Decision, terminalContent string) (bool, error) {
	attrs := map[string]string{messages.AttachmentFailures: strconv.Itoa(decision.Failures)}
	var remove []string
	if decision.Stop {
		attrs[schema.AttachmentState] = "failed"
		attrs[messages.AttrMsgContent] = terminalContent
		remove = []string{schema.AttachmentRetryAt}
	} else {
		attrs[schema.AttachmentState] = "pending"
		attrs[schema.AttachmentRetryAt] = core.TS(decision.NextAt)
	}
	return s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.Messages, Key: observed.Observed.Key, Attrs: attrs, Remove: remove, Cond: attachmentGuard(observed.Observed)})
}

func CompleteAttachments(ctx context.Context, s *store.Store, observed messages.AttachmentRetry, content string) (bool, error) {
	remove := append([]string{messages.AttrMsgAttachments}, messages.AttachmentAttrs...)
	return s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.Messages, Key: observed.Observed.Key, Attrs: map[string]string{messages.AttrMsgContent: content}, Remove: remove, Cond: attachmentGuard(observed.Observed)})
}

func DueAttachments(ctx context.Context, s *store.Store, now time.Time) ([]messages.AttachmentRetry, error) {
	items, err := objstore.IndexItems(ctx, s.Obj(), "attachments/due", objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 200)
	if err != nil {
		return nil, err
	}
	var due []messages.AttachmentRetry
	for _, it := range items {
		work, err := messages.AttachmentRetryFrom(it)
		if err != nil {
			return nil, err
		}
		if work.State != "pending" || work.NextAt.After(now) {
			continue
		}
		chat, found, err := chats.ChatItem(ctx, s, it.Key.Partition)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		if it.Key.Sort <= chat.Attrs[schema.AttrChatAgentCursor] {
			turns, err := turns.LiveTurnsInChat(ctx, s, it.Key.Partition)
			if err != nil {
				return nil, err
			}
			owned := false
			for _, turn := range turns {
				if schema.IsActiveTurnState(turn.State) && slices.Contains(turn.InputKeys, it.Key) {
					owned = true
					break
				}
			}
			if !owned {
				witness := objstore.Check{Entity: schema.Chats, Key: chat.Key, Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{tasks.AttrIs(objstore.IndexRevision, chat.Attrs[objstore.IndexRevision])}}}
				// A refusal means the chat or the message changed since it was read;
				// the next discovery rereads both and decides again.
				_, err = s.TryWriteEntities(ctx, []objstore.Check{witness}, objstore.Write{Op: objstore.Update, Entity: schema.Messages, Key: it.Key, Remove: messages.AttachmentAttrs, Cond: attachmentGuard(it)})
				if err != nil {
					return nil, err
				}
				continue
			}
		}
		due = append(due, work)
	}
	return due, nil
}
