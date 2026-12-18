package routd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

var errModelInputOrder = errors.New("older model input pending")

func (l *Loop) oldestModelInput(folder, workKey, topic string, first core.Message) (core.Message, error) {
	live, err := turns.LiveTurnsInFolder(context.Background(), l.db.Store, folder)
	if err != nil {
		return core.Message{}, err
	}
	var oldest core.Message
	for _, tc := range live {
		if tc.Folder != folder || tc.State != schema.TurnPendingRetry ||
			l.q.TopicHeldByOther(workKey, folder, tc.Topic) || siblingWebTopic(tc, first.ChatJID, topic) {
			continue
		}
		msgs, err := turns.DeferredMessages(context.Background(), l.db.Store, tc.InputKeys)
		if err != nil {
			return core.Message{}, err
		}
		if len(msgs) > 0 && (oldest.ID == "" || modelInputBefore(msgs[0], oldest)) {
			oldest = msgs[0]
		}
	}
	cursors, err := chats.InputCursorsBefore(context.Background(), l.db.Store, messages.MessageCursor(first))
	if err != nil {
		return core.Message{}, err
	}
	for jid, cursor := range cursors {
		admittedTurns, err := turns.LiveTurnsInChat(context.Background(), l.db.Store, jid)
		if err != nil {
			return core.Message{}, err
		}
		msgs, batch, err := l.pendingBatch(jid, cursor, pollBatch)
		if err != nil {
			return core.Message{}, err
		}
		for i, msg := range msgs {
			admitted := slices.ContainsFunc(admittedTurns, func(tc turns.TurnContext) bool {
				return tc.State == schema.TurnRunning && !tc.RunReturned && tc.ChatJID == jid && tc.InputLast >= messages.MessageCursor(msg)
			})
			if !msg.BotMsg && !admitted && batch.rows[i].ok && batch.rows[i].Folder == folder &&
				!l.q.TopicHeldByOther(workKey, folder, msg.Topic) && (oldest.ID == "" || modelInputBefore(msg, oldest)) {
				oldest = msg
			}
		}
	}
	return oldest, nil
}

// siblingWebTopic: the conversations of one web folder are independent, so a
// saved turn of another effective topic in the same web chat does not order
// this input.
func siblingWebTopic(tc turns.TurnContext, chatJID, topic string) bool {
	return strings.HasPrefix(chatJID, "web:") && tc.ChatJID == chatJID && tc.Topic != topic
}

func modelInputBefore(a, b core.Message) bool {
	if !a.Timestamp.Equal(b.Timestamp) {
		return a.Timestamp.Before(b.Timestamp)
	}
	if a.ID != b.ID {
		return a.ID < b.ID
	}
	return a.ChatJID < b.ChatJID
}

func (l *Loop) pendingBatch(jid, cursor string, limit int) ([]core.Message, batchResolution, error) {
	msgs, err := messages.NewMessagesForChat(context.Background(), l.db.Store, jid, cursor, limit)
	if err != nil || newestUserIdx(msgs) < 0 {
		return msgs, batchResolution{}, err
	}
	b, err := l.resolveBatch(jid, msgs)
	return msgs, b, err
}

func (l *Loop) holdModelInput(chatJID, folder, topic string, trigger []core.Message) error {
	l.q.ForgetParked(chatJID)
	l.q.MarkRefused(chatJID, folder)
	l.q.PauseProgress(replyChat(chatJID, trigger[len(trigger)-1]), topic)
	return nil
}

func (l *Loop) stopModelProbe(tc turns.TurnContext) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if tc.RunID != "" {
		killer, ok := l.runner.(RunKiller)
		if !ok {
			return fmt.Errorf("run recovery cannot kill the interrupted model probe")
		}
		err := killer.Kill(ctx, tc.RunID)
		var apiErr *runedv1.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && apiErr.Code == "unknown_run" {
			return nil
		}
		return err
	}
	stopper, ok := l.runner.(RunStopper)
	if !ok {
		return fmt.Errorf("run recovery cannot stop the interrupted model probe")
	}
	_, err := stopper.StopFolder(ctx, tc.Folder, tc.TurnID)
	return err
}
