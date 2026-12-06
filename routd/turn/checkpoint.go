package turn

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/turns"
)

func CheckpointTurnID(parent string) string {
	return fmt.Sprintf("%s%x", core.CheckpointPrefix, sha256.Sum256([]byte(parent)))
}

// ContinuationCount counts the continuations the turn's topic ran since the
// last message a person sent.
func (e *Engine) ContinuationCount(tc turns.TurnContext) (int, error) {
	count := 0
	before := e.now().Add(time.Nanosecond)
	for {
		msgs, err := messages.MessagesBefore(e.st, tc.ChatJID, before, 100)
		if err != nil {
			return 0, err
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			message := msgs[i]
			if message.Topic != tc.Topic {
				continue
			}
			if strings.HasPrefix(message.ID, core.CheckpointPrefix) && message.BotMsg && message.Sender == messages.SystemSender {
				count++
			} else if !message.BotMsg && !message.FromMe && !slices.Contains(messages.SyntheticSenders, message.Sender) {
				return count, nil
			}
		}
		if len(msgs) < 100 {
			return count, nil
		}
		before = msgs[0].Timestamp
	}
}

func (e *Engine) ContinueTurn(tc turns.TurnContext) error {
	unlockFolder := Lock("\x00checkpoint:" + tc.Folder)
	defer unlockFolder()
	unlock := Lock(tc.TurnID)
	defer unlock()
	current, exists := turns.TurnContextOf(e.st, tc.TurnID)
	if !exists || current.StatusOwed == "stopped" ||
		HasStoppedStatus(e.st, ReturnTarget(current, current.ChatJID), []string{tc.TurnID}) {
		return nil
	}
	id := CheckpointTurnID(tc.TurnID)
	if _, exists := turns.TurnContextOf(e.st, id); exists {
		e.FinishTurnLocked(e.host.Channels(), tc.TurnID, EndDone)
		return nil
	}
	count, err := e.ContinuationCount(tc)
	if err != nil {
		return err
	}
	if count >= 8 {
		if err := e.publishStatusLocked(tc, Status{Phase: "final",
			Cause: "Work stopped after eight continuations. Send a new message in this topic to resume."}); err != nil {
			return err
		}
		e.FinishTurnLocked(e.host.Channels(), tc.TurnID, EndDone)
		return nil
	}
	message, exists := messages.MessageByID(e.st, tc.ChatJID, id)
	if !exists {
		input, err := turns.DeferredMessages(context.Background(), e.st, tc.InputKeys)
		if err != nil {
			return err
		}
		message = core.Message{ID: id, ChatJID: tc.ChatJID,
			Sender: messages.SystemSender, BotMsg: true, Topic: tc.Topic,
			Timestamp: e.now(), Verb: "message",
			Content: "[continuation] Continue the work in this same session from your last progress summary and work notes. Finish the remaining work."}
		for _, source := range input {
			message.Hops = max(message.Hops, source.Hops)
			message.LinkContext = source.LinkContext
		}
		if err := AppendMessage(e.st, message); err != nil {
			return err
		}
		message, exists = messages.MessageByID(e.st, tc.ChatJID, id)
		if !exists {
			return fmt.Errorf("checkpoint input %s disappeared", id)
		}
	}
	keys, err := MessageKeys([]core.Message{message})
	if err != nil {
		return err
	}
	next := turns.TurnContext{TurnID: id, Folder: tc.Folder, Topic: tc.Topic,
		ChatJID: tc.ChatJID, Trigger: tc.Trigger, ReturnTo: tc.ReturnTo,
		TriggerMsgID: tc.TriggerMsgID,
		SessionID:    tc.SessionID,
		InputLast:    tc.InputLast, InputKeys: keys, Addressed: tc.Addressed,
		NextAttemptAt: e.now()}
	ok, err := turns.SavePendingTurn(context.Background(), e.st, next, agentCursor(e.st, tc.ChatJID))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("save continuation %s refused", id)
	}
	e.mu.Lock()
	key := DeferredWorkPrefix + id
	if !e.getGroup(key).active && !slices.Contains(e.waitingGroups, key) {
		e.pending[key] = turnReservation{folder: tc.Folder, topic: tc.Topic, cron: core.IsScheduledSender(tc.Trigger), turnID: id}
		e.waitingGroups = append(e.waitingGroups, key)
	}
	e.mu.Unlock()
	e.FinishTurnLocked(e.host.Channels(), tc.TurnID, EndDone)
	return nil
}
