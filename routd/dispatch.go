package routd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kronael/arizuko/container"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/routd/turn"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/secrets"
	"github.com/kronael/arizuko/store/tasks"
	"github.com/kronael/arizuko/store/turns"
	"github.com/kronael/arizuko/types"
)

func (l *Loop) processGroupMessages(chatJID string) error {
	l.q.SetCandidate(chatJID, true)
	defer l.q.SetCandidate(chatJID, false)
	if turnID, ok := strings.CutPrefix(chatJID, turn.DeferredWorkPrefix); ok {
		return l.replay(turnID)
	}
	return l.processChat(chatJID, false)
}

func (l *Loop) processChat(chatJID string, commandsOnly bool) (rerr error) {
	unlock := sync.OnceFunc(turn.Lock("\x00chat:" + chatJID))
	defer unlock()
	if commandsOnly {
		l.commandPasses.Delete(chatJID)
	}
	if err := l.drainInbound(chatJID); err != nil {
		return err
	}
	cursor, err := chats.AgentCursor(l.db.Store, chatJID)
	if err != nil {
		return err
	}
	msgs, b, err := l.pendingBatch(chatJID, cursor, pollBatch)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		return nil
	}
	last := msgs[len(msgs)-1]
	if !commandsOnly && len(msgs) == pollBatch {
		end := messages.MessageCursor(last)
		defer func() {
			if rerr != nil {
				return
			}
			cursor, err := chats.AgentCursor(l.db.Store, chatJID)
			if err != nil {
				rerr = err
				return
			}
			if cursor >= end {
				l.q.EnqueueMessageCheck(chatJID)
			}
		}()
	}

	if newestUserIdx(msgs) < 0 {

		// An all-bot batch is normally an agent's own output. When another folder
		// wrote it, it is a delegation that woke nothing (BUGS L2), so say so. The
		// chat's folder is READ from the mint record, never parsed from the JID —
		// the grammar is ambiguous (BUGS L4, L1).
		if author := l.directFolder(chatJID); author != "" && last.Sender != "" && last.Sender != author {
			slog.Warn("delegation woke nothing: the chat holds only bot rows, so no turn ran",
				"chat_jid", chatJID, "wrote_by", last.Sender, "chat_folder", author,
				"rows", len(msgs))
		}
		l.advance(chatJID, last)
		return nil
	}
	if !b.ok {
		l.routeMiss(chatJID, msgs, b.resolution)
		return nil
	}
	r := b.resolution
	folder := r.Folder

	steerConsumed := false
	steerIdx := steerRowIdx(msgs)
	steerMsg := msgs[steerIdx]
	hasSteerSuffix := steerIdx+1 < len(msgs)
	if commandsOnly && !l.canSteer(chatJID, steerMsg, folder, b.rows[steerIdx].AtName) {
		return nil
	}
	owned := map[string]bool{}
	live, err := turns.LiveTurnsInChat(context.Background(), l.db.Store, chatJID)
	if err != nil {
		return err
	}
	for _, tc := range live {
		if tc.State == schema.TurnPendingRetry {
			for _, key := range tc.InputKeys {
				owned[key.Sort] = true
			}
		}
	}
	if commandsOnly {
		turnID := l.q.ReservedTurn(chatJID)
		tc, ok := turns.TurnContextOf(l.db.Store, turnID)
		if ok && !tc.RunReturned {
			for _, key := range tc.InputKeys {
				owned[key.Sort] = true
			}
		}
	}
	isOwned := func(msg core.Message) bool {
		return owned[messages.MessageCursor(msg)]
	}
	var deferredSteer *core.Message
	if steerIdx > 0 && l.canSteer(chatJID, steerMsg, folder, b.rows[steerIdx].AtName) {
		for i, candidate := range msgs[:steerIdx] {
			if candidate.BotMsg || !b.rows[i].ok || isOwned(candidate) {
				continue
			}
			deferredSteer = &steerMsg
			msgs = msgs[:steerIdx]
			last = msgs[len(msgs)-1]
			break
		}
	}
	if deferredSteer == nil && l.steer(chatJID, steerMsg, folder, b.rows[steerIdx].AtName) {
		// Consumed HERE, exactly once, before anything else can fail: no steer
		// handler may run a second time because a later dispatch was refused.
		l.advance(chatJID, steerMsg)

		// A steer consumes its own row and no other: the older rows still get the
		// turn below (BUGS L104), and `last` stays at the steered row so the
		// closing advance does not walk the cursor back over the command.
		steerConsumed = true
		if !commandsOnly && hasSteerSuffix {
			l.q.EnqueueMessageCheck(chatJID)
		}
		msgs, last = msgs[:steerIdx], steerMsg
	}
	if commandsOnly && deferredSteer == nil && !steerConsumed {
		return nil
	}

	var trigger, ambient []core.Message
	addressed := map[string]bool{}
	pinned := map[string]bool{}
	for i, m := range msgs {
		switch {
		case m.BotMsg || isOwned(m):
		case b.rows[i].ok:
			if b.rows[i].AtName {
				m = l.takeAtName(chatJID, m, b.rows[i].Folder)
			}
			trigger = append(trigger, m)
			addressed[m.ID] = b.rows[i].Addressed
			pinned[m.ID] = b.rows[i].TopicPinned
		default:
			ambient = append(ambient, m)
		}
	}
	if len(ambient) > 0 {
		l.observeRows(chatJID, folder, ambient)
	}
	if len(trigger) == 0 {
		l.advance(chatJID, last)
		return nil
	}

	web := strings.HasPrefix(chatJID, "web:")
	_, pin := l.db.StickyState(chatJID)

	// web: chats dispatch one turn per topic; everyone else per sender AND
	// topic. Keying on sender alone answered an older Discord thread inside a
	// newer one (BUGS L305).
	var groups [][]core.Message
	if web {
		groups = groupByTopic(trigger)
	} else {
		groups = consecutiveRuns(trigger, func(m core.Message) string {
			return m.Sender + "\x00" + turnTopic(pin, m, pinned[m.ID])
		})
	}

	var occurrences [][]core.Message
	for _, group := range groups {
		occurrences = append(occurrences, consecutiveRuns(group, func(m core.Message) string {
			if core.IsScheduledSender(m.Sender) {
				return m.ID
			}
			return ""
		})...)
	}
	groups = l.isolateElevated(occurrences)
	if deferredSteer != nil {
		keys, err := l.savePendingBatches(chatJID, folder, pin, groups, ambient, addressed, pinned)
		if err != nil {
			return err
		}
		if l.steer(chatJID, *deferredSteer, folder, b.rows[steerIdx].AtName) {
			l.advance(chatJID, *deferredSteer)
		}
		if !commandsOnly {
			l.q.EnqueueMessageCheck(chatJID)
		}
		for _, key := range keys {
			l.q.EnqueueMessageCheck(key)
		}
		return nil
	}
	if web {
		keys, err := l.savePendingBatches(chatJID, folder, pin, groups, ambient, addressed, pinned)
		if err != nil {
			return err
		}
		for _, key := range keys {
			l.q.EnqueueMessageCheck(key)
		}
		l.advance(chatJID, last)
		return nil
	}
	unlock()

	for gi, batch := range groups {
		bl := batch[len(batch)-1]
		topic := turnTopic(pin, bl, pinned[bl.ID])

		owed := slices.ContainsFunc(batch, func(m core.Message) bool { return addressed[m.ID] })
		turnID := bl.ID
		derr := l.runBoundTurn(folder, topic, chatJID, turnID, owed, batch, ambient, nil)
		if errors.Is(derr, errModelInputOrder) {
			if gi > 0 {
				l.advanceFinished(chatJID, msgs, batch[0])
			}
			return l.holdModelInput(chatJID, folder, topic, batch)
		}
		if errors.Is(derr, turns.ErrTurnDeferred) {
			if gi > 0 {
				l.advanceFinished(chatJID, msgs, batch[0])
			}
			return l.holdModelInput(chatJID, folder, topic, batch)
		}
		if errors.Is(derr, turn.ErrBlocked) {
			if gi > 0 {
				l.advanceFinished(chatJID, msgs, batch[0])
			}
			return nil
		}
		if derr != nil {
			if gi > 0 {
				l.advanceFinished(chatJID, msgs, batch[0])
			}
			return derr
		}
		if gi+1 < len(groups) {
			l.advanceFinished(chatJID, msgs, groups[gi+1][0])
		}
	}
	l.advance(chatJID, last)
	l.q.WakeRefused(folder)
	return nil
}

// savePendingBatches saves each batch as a pending turn and returns the work
// keys that run them.
func (l *Loop) savePendingBatches(chatJID, folder, pin string, batches [][]core.Message, ambient []core.Message, addressed, pinned map[string]bool) ([]string, error) {
	var keys []string
	for _, batch := range batches {
		bl := batch[len(batch)-1]
		tc := pendingTurnContext(chatJID, folder, turnTopic(pin, bl, pinned[bl.ID]), batch, addressed)
		if err := l.q.SavePending(tc, batch, ambient); err != nil {
			return nil, err
		}
		keys = append(keys, turn.DeferredWorkPrefix+tc.TurnID)
	}
	return keys, nil
}

// turnTopic is the topic a turn runs in: the row's own when its route pins one,
// else the chat's sticky pin, else the row's.
func turnTopic(pin string, m core.Message, pinned bool) string {
	if pinned || pin == "" {
		return m.Topic
	}
	return pin
}

// pendingTurnContext is the saved turn of one batch: the id is the newest row's.
func pendingTurnContext(chatJID, folder, topic string, batch []core.Message, addressed map[string]bool) turns.TurnContext {
	last := batch[len(batch)-1]
	return turns.TurnContext{TurnID: last.ID, ChatJID: chatJID, Folder: folder,
		Topic: topic, Trigger: last.Sender, ReturnTo: last.ForwardedFrom,
		TriggerMsgID: last.ID, InputLast: messages.MessageCursor(last),
		Addressed: slices.ContainsFunc(batch, func(m core.Message) bool { return addressed[m.ID] })}
}

func (l *Loop) advanceFinished(chatJID string, msgs []core.Message, first core.Message) {
	p := slices.IndexFunc(msgs, func(m core.Message) bool { return m.ID == first.ID })
	if p <= 0 {
		return
	}
	l.advance(chatJID, msgs[p-1])
}

// advanceObserved moves a finished turn's observed watermark. It rides the
// success path of the turn that read it: a re-fed turn must still see the
// context the failed attempt saw (BUGS L58).
func (l *Loop) advanceObserved(folder, topic, ts string) {
	if ts == "" {
		return
	}
	if err := chats.AdvanceObservedCursor(l.db.Store, folder, topic, ts); err != nil {
		slog.Error("observed cursor advance failed — the topic re-sees this window next turn",
			"folder", folder, "topic", topic, "ts", ts, "err", err)
	}
}

// steerRowIdx picks the row `steer` is offered: the OLDEST slash command in
// the batch, else the newest non-bot row. Scanning the newest row only let a
// `/root` with any row after it reach the agent as plain text (BUGS L336); the
// oldest keeps the consume contract — rows behind it get their turn, rows
// after it stay above the cursor (BUGS L104).
func steerRowIdx(msgs []core.Message) int {
	for i, m := range msgs {
		if IsSteerCommand(m) {
			return i
		}
	}
	return newestUserIdx(msgs)
}

// newestUserIdx returns the position of the newest non-bot message, or -1 for
// an all-bot batch. The index, not the row: the rows behind it are the other
// half of the answer (BUGS L104).
func newestUserIdx(msgs []core.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if !msgs[i].BotMsg {
			return i
		}
	}
	return -1
}

func replyChat(chatJID string, last core.Message) string {
	if last.ForwardedFrom != "" {
		return last.ForwardedFrom
	}
	return chatJID
}

// isolateElevated cuts every batch around a row marked in pendingElevation, so
// the root turn holds only the /root issuer's row and its trigger is the
// issuer; another sender's row runs in its own unelevated turn (BUGS L666).
func (l *Loop) isolateElevated(groups [][]core.Message) [][]core.Message {
	var out [][]core.Message
	for _, g := range groups {
		start := 0
		for i, m := range g {
			if _, ok := l.pendingElevation.Load(m.ID); !ok {
				continue
			}
			if i > start {
				out = append(out, g[start:i])
			}
			out = append(out, g[i:i+1])
			start = i + 1
		}
		if start < len(g) {
			out = append(out, g[start:])
		}
	}
	return out
}

func (l *Loop) runBoundTurn(folder, topic, chatJID, turnID string, addressed bool, trigger, ambient []core.Message, saved *turns.TurnContext) (rerr error) {
	last := trigger[len(trigger)-1]

	elevated := false

	ctx := obs.WithTurn(context.Background(), l.instanceName, turnID)
	ctx, endSpan := obs.StartSpan(ctx, "turn",
		"folder", folder, "jid", chatJID, "turn_id", turnID)
	start := time.Now()
	defer func() {
		outcome := "success"
		if errors.Is(rerr, turn.ErrBlocked) || errors.Is(rerr, errModelInputOrder) {
			outcome = "blocked"
		} else if errors.Is(rerr, turns.ErrTurnDeferred) {
			outcome = "deferred"
		} else if rerr != nil {
			outcome = "error"
		}
		elapsed := time.Since(start)
		obs.RecordTurn(folder, outcome, elapsed.Seconds())
		level := slog.LevelInfo
		attrs := []any{"folder", folder, "turn_id", turnID, "outcome", outcome, "duration_ms", elapsed.Milliseconds()}
		if outcome == "error" || outcome == "deferred" {
			level = slog.LevelWarn
			attrs = append(attrs, "err", rerr)
		}
		slog.Log(ctx, level, "turn finished", attrs...)
		endSpan(rerr)
	}()

	_, registered, err := groups.GroupByFolderChecked(l.db.Store, folder)
	if err != nil && !registered {
		return err
	}
	if !registered {
		slog.Error("dispatch refused: unregistered group", "folder", folder, "jid", chatJID, "turn_id", turnID)
		turn.RecordTaskOutcome(l.db.Store, "", turns.TurnContext{TurnID: turnID}, tasks.RunError, "the group is not registered", nil)
		if err := l.q.PublishStatus(turns.TurnContext{TurnID: turnID, Folder: folder, ChatJID: chatJID, ReturnTo: last.ForwardedFrom, Topic: topic}, turn.Status{Phase: "setup"}); err != nil {
			return err
		}
		if saved != nil {
			l.q.FinishTurn(nil, turnID, turn.EndClosed)
		}
		return nil
	}
	inputKeys, err := turn.MessageKeys(trigger)
	if err != nil {
		return err
	}
	workKey := chatJID
	if saved != nil {
		workKey = turn.DeferredWorkPrefix + turnID
	}
	l.q.SetFolder(workKey, folder)
	oldest, err := l.oldestModelInput(folder, workKey, topic, trigger[0])
	if err != nil {
		return err
	}
	if oldest.ID != "" && modelInputBefore(oldest, trigger[0]) {
		return errModelInputOrder
	}
	if !l.q.Reserve(workKey, folder, topic, core.IsScheduledSender(last.Sender), turnID) {
		if saved == nil && addressed {
			l.q.NoteParked(folder, chatJID, replyChat(chatJID, last), topic)
		}
		return turn.ErrBlocked
	}
	defer l.q.Release(workKey)
	prior := ""
	switch {
	case saved == nil:
		prior = l.db.GetAgentCursor(chatJID)
	case firstAttempt(saved):
		prior = saved.PriorCursor
	}
	// Sessions are per topic, so a topic with a session is idle since its own
	// newest input, not since the chat's cursor. A topic with none before this
	// one keeps the cursor.
	resumable := prior != "" && l.db.SessionID(folder, topic) != ""
	if resumable {
		row, found, err := l.db.lastTopicInput(ctx, chatJID, topic, messages.MessageCursor(trigger[0]))
		if err != nil {
			return err
		}
		if found {
			prior = messages.MessageCursor(row)
		}
	}
	if !core.IsIsolatedSender(last.Sender) && !strings.HasPrefix(turnID, core.CheckpointPrefix) {
		if resumable && l.sessionIdleExpired(prior) && !l.turnDone(turnID) {
			slog.Info("session: resetting on idle expiry",
				"folder", folder, "topic", topic, "jid", chatJID, "threshold", l.sessionIdle)
			if err := chats.DeleteSession(l.db.Store, folder, topic); err != nil {
				return err
			}
		}
	}
	ambientKeys, err := turn.MessageKeys(ambient)
	if err != nil {
		return err
	}
	triggerMsgID := last.ID
	if saved != nil && strings.HasPrefix(turnID, core.CheckpointPrefix) {
		triggerMsgID = saved.TriggerMsgID
	}
	admission := turns.TurnAdmission{AttemptID: randHex(16),
		InputLast: messages.MessageCursor(last), InputKeys: inputKeys, AmbientKeys: ambientKeys,
		Addressed: addressed, TriggerMsgID: triggerMsgID}
	if l.media.Enabled {
		for i := range trigger {
			if err := l.enrichAttachments(ctx, &trigger[i], folder, true); err != nil {
				var deferred *attachmentDeferred
				if !errors.As(err, &deferred) {
					return err
				}
				if saved != nil {
					due := deferred.at
					if saved.NextAttemptAt.After(due) {
						due = saved.NextAttemptAt
					}
					if _, err := turns.RequeueDeferredTurn(ctx, l.db.Store, *saved, due); err != nil {
						return err
					}
				}
				return turn.ErrBlocked
			}
		}
	}
	unlock := turn.Lock(turnID)
	work, live, err := l.q.Admit(turns.TurnContext{TurnID: turnID, Folder: folder, Topic: topic,
		ChatJID: chatJID, Trigger: last.Sender, ReturnTo: last.ForwardedFrom,
		InputLast: admission.InputLast}, &admission, saved)
	unlock()
	if errors.Is(err, turn.ErrBlocked) {
		l.q.PauseProgress(replyChat(chatJID, last), topic)
		logged := l.q.Hold(workKey, folder, work.Held.Episode)
		if !logged {
			slog.Warn("admission holds the turn", "folder", folder, "jid", chatJID, "turn_id", turnID,
				"held_folder", work.Held.Folder, "reason", work.Held.Reason,
				"next_probe_at", core.TS(work.Held.NextProbeAt))
		}
		return turn.ErrBlocked
	}
	if err != nil || !live {
		return err
	}
	launched := false
	requeueAt := l.q.Now()
	if saved != nil {
		defer func() {
			current, ok := turns.TurnContextOf(l.db.Store, turnID)
			if ok && current.State == schema.TurnRunning && current.AttemptID == admission.AttemptID && !launched {
				_, err := turns.RequeueDeferredTurn(ctx, l.db.Store, current, requeueAt)
				if err != nil {
					rerr = err
				}
			}
		}()
	}

	if firstAttempt(saved) {
		for i := range trigger {
			if _, ok := l.pendingElevation.LoadAndDelete(trigger[i].ID); ok {
				elevated = true
			}
		}
	}
	tc := turns.TurnContext{TurnID: turnID, Folder: folder, AttemptID: admission.AttemptID}
	started := false
	defer func() {
		if !started && errors.Is(rerr, turn.ErrDependencyDown) {
			current, _ := turns.TurnContextOf(l.db.Store, turnID)
			_, err := l.q.Complete(current, runedv1.RunOutcome{}, rerr, work)
			if err != nil {
				rerr = err
			}
		}
		if work.Probe != nil && (!started || rerr == nil || errors.Is(rerr, turns.ErrTurnDeferred)) {
			if err := l.q.Rearm(*work.Probe); err != nil {
				rerr = err
			}
		}
	}()

	fresh := l.emitSystemEvents(folder, topic, prior)
	lineageCreated := l.ensureTopicWithFork(folder, topic, l.forkParent(folder, last))
	unstarted := true
	defer func() {
		if unstarted {
			l.undoUnstartedSession(folder, topic, fresh, lineageCreated)
		}
	}()
	rendered, observedMark := l.buildBoundPrompt(folder, topic, trigger, ambient, saved != nil && !firstAttempt(saved), fresh)

	if tc, ok := turns.TurnContextOf(l.db.Store, turnID); ok && tc.RetryCount > 0 {
		rendered = retryNoteBlock(tc.RetryCount) + rendered
	}

	_ = chats.SetLastReply(l.db.Store, chatJID, topic, triggerMsgID, folder)

	if l.srv != nil {
		ipcDir, err := l.folders.IpcPath(folder)
		if err != nil {
			return fmt.Errorf("%w: resolve turn mcp path: %w", turn.ErrDependencyDown, err)
		}
		turnDir := groupfolder.TurnIpcDir(ipcDir, turnID)
		stop, err := l.srv.ServeTurnMCP(turnMCP{
			folder: folder, topic: topic, chatJID: chatJID, turnID: turnID, trigger: last.Sender, elevated: elevated,
			attempt: tc.AttemptID, returnTo: last.ForwardedFrom,
		}, turnDir)
		if err != nil {
			return fmt.Errorf("%w: serve turn mcp: %w", turn.ErrDependencyDown, err)
		}
		defer func() {
			stop()
			// runed removed its files when the run returned; a dir it left
			// non-empty stays for its hourly sweep
			_ = os.Remove(turnDir)
		}()
	}

	gwKey, err := l.mintTurnKey(ctx, folder, turnID, turnCallerSub(last.Sender))
	if err != nil {
		return err
	}
	defer l.revokeTurnKey(folder, turnID, gwKey)
	if gwKey.Hash != "" {
		if err := turns.SetTurnGatewayKey(l.db.Store, turnID, gwKey.Hash); err != nil {
			slog.Error("turn's gateway key not recorded; its cost becomes unreadable",
				"folder", folder, "turn_id", turnID, "err", err)
		}
	}

	slog.Info("dispatch run", "folder", folder, "topic", topic, "turn_id", turnID,
		"chat_jid", chatJID, "trigger", last.Sender)

	replyJID := replyChat(chatJID, last)
	l.q.ForgetParked(chatJID)
	l.q.BeginProgress(replyJID, topic)

	progress := addressed && turn.CanShowProgress(l.channels, replyJID)
	currentStatus, _ := turns.TurnContextOf(l.db.Store, turnID)
	if err := l.q.PublishOwedStatus(currentStatus); err != nil {
		return err
	}
	started = true
	launched = true
	out, derr := l.dispatchRun(ctx, folder, topic, replyJID, turnID, last.Sender, rendered, elevated, progress, gwKey.Key)
	unstarted = out.Busy || derr != nil && runedUnreachable(derr)
	closed, closedOK := turns.TurnContextOf(l.db.Store, turnID)
	if closedOK && closed.State == schema.TurnDone && closed.RunReturned {
		l.q.FinishTurn(l.channels, turnID, turn.EndClosed)
		return nil
	}
	tc.RunID = out.RunID
	if derr != nil {
		l.q.PauseProgress(replyJID, topic)
		if err := turns.SetRunReturned(l.db.Store, turnID, out.RunID); err != nil {
			return err
		}
		current, _ := turns.TurnContextOf(l.db.Store, turnID)
		result, err := turns.GetTurnResult(l.db.Store, folder, turnID)
		if err != nil {
			return err
		}
		checkpoint := result.Status == "checkpoint"
		if !errors.Is(derr, context.Canceled) && !errors.Is(derr, context.DeadlineExceeded) && !checkpoint {
			if _, err := l.q.Interrupt(current); err != nil {
				return err
			}
			var apiErr *runedv1.APIError
			if current.ProviderFailureAttempt == tc.AttemptID ||
				(!runedUnreachable(derr) && !errors.As(derr, &apiErr)) {
				if err := l.stopModelProbe(current); err != nil {
					return err
				}
			}
		}
		deferred, err := l.q.Complete(current, out, derr, work)
		if err != nil {
			return err
		}
		if deferred && (checkpoint || errors.Is(derr, context.DeadlineExceeded)) {
			return nil
		}
		if errors.Is(derr, context.Canceled) || errors.Is(derr, context.DeadlineExceeded) {
			l.q.FinishTurn(l.channels, turnID, turn.EndFailed)
			return nil
		}
		slog.Warn("dispatch run transport failure", "folder", folder, "turn_id", turnID, "err", derr)
		if runedUnreachable(derr) {
			derr = fmt.Errorf("%w: %w", turn.ErrDependencyDown, derr)
		}
		return derr
	}
	if out.Busy {
		out.Outcome = runedv1.OutcomeError
	}

	current, exists, err := turns.ReadTurnContext(ctx, l.db.Store, turnID)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("claimed turn %s disappeared", turnID)
	}
	if current.AttemptID != admission.AttemptID {
		return schema.ErrRefused
	}
	if err := turns.SetRunReturned(l.db.Store, turnID, out.RunID); err != nil {
		return err
	}
	current.RunReturned = true
	deferred, err := l.q.Complete(current, out, nil, work)
	if err != nil {
		return err
	}
	if deferred {
		if !out.Busy {
			l.q.PauseProgress(replyJID, topic)
		}
		return nil
	}
	if out.Outcome == runedv1.OutcomeError {
		tc, _ := turns.TurnContextOf(l.db.Store, turnID)

		slog.Warn("run outcome error", "folder", folder, "turn_id", turnID, "err", out.Error,
			"retry_count", tc.RetryCount)
		_ = messages.MarkMessagesErrored(context.Background(), l.db.Store, trigger)
		if err := chats.MarkChatErrored(l.db.Store, replyJID); err != nil {
			slog.Error("flag chat errored", "jid", replyJID, "err", err)
		}
		l.q.FinishTurn(l.channels, turnID, turn.EndFailed)
		// A run that failed for good without submit_turn still owes the turn's
		// readers a result. A stopped turn carries no failure cause.
		if tc.FailureCause != "" {
			failure := turn.RenderStatus(turn.Status{Phase: "final", Cause: tc.FailureCause})
			first, err := turns.RecordTurnResult(l.db.Store, folder, turnID, "", "error", failure, turns.TurnUsage{})
			if err != nil {
				return err
			}
			if first {
				l.publishRoundDone(tc.ChatJID, turnID, "error", failure)
			}
		}
		return nil
	}
	end := turn.EndDone
	result, err := turns.GetTurnResult(l.db.Store, folder, turnID)
	if err != nil {
		return err
	}
	switch result.Status {
	case "error":
		end = turn.EndFailed
	case "success":
		for _, jid := range slices.Compact([]string{chatJID, replyJID}) {
			_ = chats.ClearChatErrored(l.db.Store, jid)
		}
	}
	if out.Outcome == runedv1.OutcomeOK && result.Status == "pending" {
		delivered, err := turn.Delivered(l.db.Store, current)
		if err != nil {
			return err
		}
		if !delivered {
			slog.Error("silent turn: clean run delivered nothing",
				"folder", folder, "turn_id", turnID, "jid", chatJID)
			obs.RecordSilentTurn(folder)
			end = turn.EndFailed
			current, _ := turns.TurnContextOf(l.db.Store, turnID)
			if err := l.q.PublishStatus(current, turn.Status{Phase: "silent"}); err != nil {
				return err
			}
		}
	}
	l.q.FinishTurn(l.channels, turnID, end)
	l.advanceObserved(folder, topic, observedMark)
	return nil
}

// turnDone reports whether a turn ended already: a finished batch that is fed
// again must not drop the session it opened.
func (l *Loop) turnDone(turnID string) bool {
	tc, ok := turns.TurnContextOf(l.db.Store, turnID)
	return ok && tc.State == schema.TurnDone
}

func (l *Loop) forkParent(folder string, last core.Message) string {
	if last.ReplyToID == "" {
		return ""
	}
	parent := l.db.TopicByID(last.ChatJID, last.ReplyToID)
	if _, ok := chats.GetSession(l.db.Store, folder, parent); !ok {
		return ""
	}
	return parent
}

func (l *Loop) ensureTopicWithFork(folder, topic, parent string) (inserted bool) {
	childUUID := core.NewSessionID()
	inserted, err := chats.EnsureTopicLineage(l.db.Store, folder, topic, parent, childUUID)
	if err != nil {
		slog.Warn("ensureTopicWithFork: lineage insert failed",
			"folder", folder, "topic", topic, "err", err)
		return false
	}
	if inserted {
		l.inheritParentSession(folder, parent, topic, childUUID)
	}
	return inserted
}

// undoUnstartedSession forgets the session recorded for a run that runed never
// started, so the replay is the topic's first run again.
func (l *Loop) undoUnstartedSession(folder, topic string, fresh, lineageCreated bool) {
	var err error
	switch {
	case lineageCreated:
		err = chats.DeleteSession(l.db.Store, folder, topic)
	case fresh:
		err = chats.ClearSessionID(l.db.Store, folder, topic)
	}
	if err != nil {
		slog.Error("unstarted session not forgotten; the replay resumes it",
			"folder", folder, "topic", topic, "err", err)
	}
}

// inheritParentSession copies the parent's transcript under childUUID or, when
// it cannot, clears the child's observed cursor. Both halves are one rule: the
// fork's observed_cursor=now stamp is right ONLY while a transcript carries
// the rest (BUGS L54). Every fork path goes through here.
func (l *Loop) inheritParentSession(folder, parent, childTopic, childUUID string) {
	if l.copyParentSession(folder, parent, childUUID) {
		return
	}
	if err := chats.ClearObservedCursor(l.db.Store, folder, childTopic); err != nil {
		slog.Warn("inheritParentSession: clearing the observed cursor failed — the child topic starts with no context",
			"folder", folder, "topic", childTopic, "err", err)
	}
}

func (l *Loop) copyParentSession(folder, parent, childUUID string) bool {
	parentUUID, ok := chats.GetSession(l.db.Store, folder, parent)
	if !ok || parentUUID == "" {
		return false
	}
	groupDir, err := l.folders.GroupPath(folder)
	if err != nil {
		slog.Warn("copyParentSession: group path", "folder", folder, "err", err)
		return false
	}
	copied, err := container.CopySession(groupDir, parentUUID, childUUID)
	if err != nil {
		slog.Warn("copyParentSession: cp failed",
			"folder", folder, "parent", parent,
			"parentUUID", parentUUID, "childUUID", childUUID, "err", err)
		return false
	}
	return copied
}

func consecutiveRuns(msgs []core.Message, key func(core.Message) string) [][]core.Message {
	if len(msgs) == 0 {
		return nil
	}
	var batches [][]core.Message
	for i, m := range msgs {
		if i == 0 || key(m) != key(msgs[i-1]) {
			batches = append(batches, nil)
		}
		batches[len(batches)-1] = append(batches[len(batches)-1], m)
	}
	return batches
}

func groupByTopic(msgs []core.Message) [][]core.Message {
	return consecutiveRuns(msgs, func(m core.Message) string { return m.Topic })
}

func retryNoteBlock(attempt int) string {
	return fmt.Sprintf("<system-note>This is retry attempt %d. "+
		"The previous attempt did not complete. Check what it did first: files, commits, messages you sent. "+
		"Do not send or do the same thing twice.</system-note>\n", attempt)
}

// turnCallerSub is the ONE rule for "who is this turn acting on behalf of":
// spawn-time secrets, connector secrets, the budget gate and cost attribution
// all read it. A timed or system trigger resolves to routd itself; every other
// sender passes VERBATIM — filtering by scheme empties `user_sub` in cost_log
// (BUGS L69). It is NOT the tool-call authorization principal, which is
// folder:<path> (BUGS B2).
func turnCallerSub(trigger string) string {
	if isSystemTrigger(trigger) {
		return "service:routd"
	}
	return trigger
}

func isSystemTrigger(trigger string) bool {

	return trigger == "" || trigger == "timed" || strings.HasPrefix(trigger, "timed-") || strings.HasPrefix(trigger, "system")
}

// runedUnreachable reports whether routd never reached runed: nothing ran, so
// the failure is boot order or a restart, not a verdict on the folder. An
// APIError is a refusal runed answered, which IS attributable; a mid-run
// deadline is also a bare error but the run DID start, so this stays narrow.
func runedUnreachable(err error) bool {
	var apiErr *runedv1.APIError
	if errors.As(err, &apiErr) {
		return false
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}

	return errors.Is(err, syscall.ECONNREFUSED)
}

func (l *Loop) dispatchRun(ctx context.Context, folder, topic, chatJID, turnID, trigger, batch string, elevated, progress bool, gatewayKey string) (runedv1.RunOutcome, error) {
	var cancel context.CancelFunc
	if l.runTimeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, l.runTimeout)
		defer cancel()
	}

	req, account, err := l.runRequest(folder, topic, chatJID, turnID, trigger, elevated, progress)
	if errors.As(err, new(groupAgentError)) {
		return runedv1.RunOutcome{Outcome: runedv1.OutcomeError, Terminal: true, Error: err.Error()}, nil
	}
	if err != nil {
		return runedv1.RunOutcome{}, err
	}
	sessionID := ""
	if req.Isolated {
		if tc, ok := turns.TurnContextOf(l.db.Store, turnID); ok {
			sessionID = tc.SessionID
		}
	} else {
		sessionID = l.db.SessionID(folder, topic)

		if sessionID == "" {
			sessionID = core.NewSessionID()
			if err := chats.SetSession(l.db.Store, folder, topic, sessionID); err != nil {
				return runedv1.RunOutcome{}, fmt.Errorf("persist the session of %s#%s: %w", folder, topic, err)
			}
		}
	}
	req.SessionID = sessionID
	req.MessageBatch = batch
	req.ModelGatewayKey = gatewayKey
	return l.runGuest(ctx, req, account)
}

// runGuest runs one guest and keeps the logins of account that it refreshed.
func (l *Loop) runGuest(ctx context.Context, req runedv1.RunRequest, account string) (runedv1.RunOutcome, error) {
	out, err := l.runner.Run(ctx, req)
	for key, refreshed := range out.Logins {
		if saveErr := secrets.RefreshLogin(l.db.Store, account, key, req.Secrets[key], refreshed); saveErr != nil {
			slog.Error("refreshed login not saved; the next turn presents the old token",
				"account", account, "key", key, "err", saveErr)
		}
	}
	// a caller answers with out, and a credential goes no further than here
	out.Logins = nil
	return out, err
}

// groupAgentError is ParseGroupAgent's refusal, told apart from a config read failure.
type groupAgentError struct{ error }

func (l *Loop) runRequest(folder, topic, chatJID, turnID, trigger string, elevated, progress bool) (req runedv1.RunRequest, account string, err error) {
	account, err = l.db.AccountOf(turnCallerSub(trigger))
	if err != nil {
		return runedv1.RunRequest{}, "", err
	}

	harness, agentValue, mounts, err := groups.GroupConfig(l.db.Store, folder)
	if err != nil {
		return runedv1.RunRequest{}, "", err
	}
	agent, err := groups.ParseGroupAgent(agentValue)
	if err != nil {
		return runedv1.RunRequest{}, "", fmt.Errorf("group %q: %w", folder, groupAgentError{err})
	}

	allowlist, _ := groups.ResolveAllowlist(l.db.Store, folder)

	modelKeys, err := l.db.EnvProfileSecrets(account)
	if err != nil {
		return runedv1.RunRequest{}, "", err
	}
	for _, login := range secrets.Logins {
		if modelKeys[login.Key] != "" && l.gateway == nil {
			allowlist = append(allowlist, login.Hosts...)
		}
	}

	policy := l.db.FolderPolicy(folder)
	shellEnv, err := l.db.ShellEnvSecrets(policy, folder)
	if err != nil {
		return runedv1.RunRequest{}, "", err
	}
	maps.Copy(modelKeys, shellEnv)

	egress := elevated || policy.Allows("egress", folder, nil)
	if egress {
		allowlist = append(allowlist, "*")
	}
	webPublish := elevated || policy.Allows("web:publish", folder, nil)
	ghWrite := elevated || policy.Allows("gh:write", folder, nil)

	slog.Info("dispatch capabilities resolved",
		"folder", folder, "turn_id", turnID, "elevated", elevated,
		"egress", egress, "web_publish", webPublish,
		"gh_write", ghWrite,
		"shell_env", slices.Sorted(maps.Keys(shellEnv)))
	packages, managed, err := l.db.SelectedPackages(folder)
	if err != nil {
		return runedv1.RunRequest{}, "", err
	}
	var task core.Task
	if id := core.ScheduledTaskID(turnID); id != "" {
		if task, _, err = tasks.TaskByID(l.db.Store, id); err != nil {
			return runedv1.RunRequest{}, "", err
		}
	}
	return runedv1.RunRequest{
		Command:      task.Command,
		CommandSeen:  task.CommandSeen,
		Agent:        agent,
		Packages:     packages,
		ManagedFiles: managed,
		Folder:       types.Folder(folder),
		Topic:        topic,
		ChatJID:      chatJID,

		TriggerSender:   trigger,
		TurnID:          turnID,
		Mounts:          mounts,
		Harness:         harness,
		Isolated:        core.IsIsolatedSender(trigger),
		Elevated:        elevated,
		Progress:        progress,
		WebPublish:      webPublish,
		GHWrite:         ghWrite,
		EgressAllowlist: allowlist,
		Secrets:         modelKeys,
	}, account, nil
}

// mintTurnKey is the turn's own virtual key at the model gateway
// (routd/README.md): TTL = the run ceiling, attributed to the folder and the
// caller, revoked by revokeTurnKey even after ctx is cancelled. The alias
// ends in random hex because a retry re-dispatches the SAME turn_id. The
// gateway's team and caps are reconciled first, since the mint needs the team.
// A gateway that will not answer the reconcile or the mint is a dependency
// outage: no guest starts. With no gateway the key is empty.
func (l *Loop) mintTurnKey(ctx context.Context, folder, turnID, caller string) (turnKey, error) {
	if err := l.reconcileCaps(ctx, folder, caller); err != nil {
		slog.Error("model gateway did not answer the cap reconcile; no spawn",
			"folder", folder, "turn_id", turnID, "err", err)
		return turnKey{}, fmt.Errorf("%w: model gateway cap reconcile: %w",
			turn.ErrDependencyDown, err)
	}
	if l.gateway == nil {
		return turnKey{}, nil
	}
	key, err := l.gateway.mint(ctx, "arizuko-"+turnID+"-"+randHex(4),
		folder, turnID, caller, l.runTimeout)
	if err != nil {
		slog.Error("model gateway refused to mint this turn's key; no spawn",
			"folder", folder, "turn_id", turnID, "err", err)
		return turnKey{}, fmt.Errorf("%w: model gateway mint: %w",
			turn.ErrDependencyDown, err)
	}
	return key, nil
}

func (l *Loop) revokeTurnKey(folder, turnID string, key turnKey) {
	if l.gateway == nil {
		return
	}
	if err := l.gateway.revoke(context.Background(), key.Key); err != nil {
		slog.Error("model gateway key not revoked; it stands until its TTL expires",
			"folder", folder, "turn_id", turnID, "err", err)
	}
}

// firstAttempt reports whether a turn has not run yet: a direct turn, or a saved
// turn handed off but never retried. A checkpoint continuation is saved by an
// earlier run and never counts.
func firstAttempt(saved *turns.TurnContext) bool {
	return saved == nil || (saved.RetryCount == 0 && !strings.HasPrefix(saved.TurnID, core.CheckpointPrefix))
}

func (l *Loop) replay(turnID string) error {
	ctx := context.Background()
	tc, ok, err := turns.ReadTurnContext(ctx, l.db.Store, turnID)
	if err != nil || !ok || tc.State != schema.TurnPendingRetry || l.q.Now().Before(tc.NextAttemptAt) {
		return err
	}
	trigger, err := turns.DeferredMessages(ctx, l.db.Store, tc.InputKeys)
	if err != nil {
		return fmt.Errorf("replay turn %s: %w", turnID, err)
	}
	if len(trigger) == 0 {
		return fmt.Errorf("replay turn %s: no saved input", turnID)
	}
	ambient, err := turns.DeferredMessages(ctx, l.db.Store, tc.AmbientKeys)
	if err != nil {
		return fmt.Errorf("replay turn %s: %w", turnID, err)
	}
	last := &trigger[len(trigger)-1]
	last.Sender, last.ForwardedFrom = tc.Trigger, tc.ReturnTo
	if strings.HasPrefix(tc.TurnID, core.CheckpointPrefix) {
		last.BotMsg = false
	}
	err = l.runBoundTurn(tc.Folder, tc.Topic, tc.ChatJID,
		tc.TurnID, tc.Addressed, trigger, ambient, &tc)
	if errors.Is(err, errModelInputOrder) {
		l.q.MarkRefused(turn.DeferredWorkPrefix+turnID, tc.Folder)
		l.q.PauseProgress(replyChat(tc.ChatJID, *last), tc.Topic)
		return nil
	}
	if errors.Is(err, turn.ErrBlocked) {
		return nil
	}
	if err == nil {
		l.q.WakeRefused(tc.Folder)
	}
	return err
}
