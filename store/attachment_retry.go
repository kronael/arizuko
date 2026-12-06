package store

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
)

func ReadAttachmentRetry(ctx context.Context, s *Store, m core.Message) (AttachmentRetry, bool, error) {
	it, found, err := s.MessageAt(ctx, m.ChatJID, m.ID)
	if err != nil || !found {
		return AttachmentRetry{}, found, err
	}
	result, err := AttachmentRetryFrom(it)
	return result, true, err
}

func attachmentGuard(it objstore.Item) objstore.Cond {
	guard := objstore.Cond{Item: objstore.ItemPresent}
	for _, key := range []string{objstore.IndexRevision, AttrMsgAttachments, AttrMsgContent} {
		cmp := objstore.Cmp{Attr: key, Op: objstore.Absent}
		if value, ok := it.Attrs[key]; ok {
			cmp.Op, cmp.Value = objstore.Eq, value
		}
		guard.Where = append(guard.Where, cmp)
	}
	return guard
}

func DeferAttachments(ctx context.Context, s *Store, observed AttachmentRetry, decision retry.Decision, terminalContent string) (bool, error) {
	attrs := map[string]string{AttachmentFailures: strconv.Itoa(decision.Failures)}
	var remove []string
	if decision.Stop {
		attrs[AttachmentState] = "failed"
		attrs[AttrMsgContent] = terminalContent
		remove = []string{AttachmentRetryAt}
	} else {
		attrs[AttachmentState] = "pending"
		attrs[AttachmentRetryAt] = core.TS(decision.NextAt)
	}
	return s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: Messages, Key: observed.Observed.Key, Attrs: attrs, Remove: remove, Cond: attachmentGuard(observed.Observed)})
}

func CompleteAttachments(ctx context.Context, s *Store, observed AttachmentRetry, content string) (bool, error) {
	remove := append([]string{AttrMsgAttachments}, AttachmentAttrs...)
	return s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: Messages, Key: observed.Observed.Key, Attrs: map[string]string{AttrMsgContent: content}, Remove: remove, Cond: attachmentGuard(observed.Observed)})
}

func DueAttachments(ctx context.Context, s *Store, now time.Time) ([]AttachmentRetry, error) {
	items, err := objstore.IndexItems(ctx, s.Obj(), "attachments/due", objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 200)
	if err != nil {
		return nil, err
	}
	var due []AttachmentRetry
	for _, it := range items {
		work, err := AttachmentRetryFrom(it)
		if err != nil {
			return nil, err
		}
		if work.State != "pending" || work.NextAt.After(now) {
			continue
		}
		chat, found, err := s.ChatItem(ctx, it.Key.Partition)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		if it.Key.Sort <= chat.Attrs[AttrChatAgentCursor] {
			turns, err := s.LiveTurnsInChat(ctx, it.Key.Partition)
			if err != nil {
				return nil, err
			}
			owned := false
			for _, turn := range turns {
				if IsActiveTurnState(turn.State) && slices.Contains(turn.InputKeys, it.Key) {
					owned = true
					break
				}
			}
			if !owned {
				witness := objstore.Check{Entity: Chats, Key: chat.Key, Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{AttrIs(objstore.IndexRevision, chat.Attrs[objstore.IndexRevision])}}}
				// A refusal means the chat or the message changed since it was read;
				// the next discovery rereads both and decides again.
				_, err = s.TryWriteEntities(ctx, []objstore.Check{witness}, objstore.Write{Op: objstore.Update, Entity: Messages, Key: it.Key, Remove: AttachmentAttrs, Cond: attachmentGuard(it)})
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
