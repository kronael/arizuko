package routd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store"
)

const (
	verbStatus       = "status"
	progressMark     = "⏳ "
	doneMark         = "✓ "
	failedMark       = "✗ "
	progressLimit    = 1999 - len(progressMark)
	progressInterval = 5 * time.Second
)

func safeProgressText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		switch r {
		case '@':
			return '＠'
		case '*':
			return '∗'
		case '_':
			return '＿'
		case '`':
			return '｀'
		case '~':
			return '～'
		case '[':
			return '［'
		case ']':
			return '］'
		case '(':
			return '（'
		case ')':
			return '）'
		case '<':
			return '＜'
		case '>':
			return '＞'
		case '#':
			return '＃'
		case '\\':
			return '＼'
		}
		return r
	}, text)
}

func cutProgress(text string, budget int) string {
	if len(text) <= budget {
		return text
	}
	if budget <= 0 {
		return ""
	}
	for budget > 0 && !utf8.RuneStart(text[budget]) {
		budget--
	}
	return text[:budget]
}

func boundProgress(text string) string { return cutProgress(text, progressLimit) }

func renderChecklist(progress *turnProgress) string {
	var lines []string
	current := -1
	for _, source := range []string{"claude", "codex"} {
		for _, item := range progress.sources[source] {
			mark, label := "☐", item.Content
			if item.Status == "completed" {
				mark = "☑"
			}
			if item.Status == "in_progress" {
				mark = "⏳"
				if current < 0 {
					current = len(lines)
				}
				if item.ActiveForm != nil && *item.ActiveForm != "" {
					label = *item.ActiveForm
				}
			}
			lines = append(lines, mark+" "+safeProgressText(label))
		}
	}
	if len(lines) == 0 {
		return "No remaining tasks."
	}
	joined := strings.Join(lines, "\n")
	if len(joined) <= progressLimit {
		return joined
	}
	if current < 0 {
		current = 0
	}
	reserve := len(fmt.Sprintf("\n… %d tasks omitted", len(lines)-1))
	selected := make([]string, len(lines))
	selected[current] = cutProgress(lines[current], progressLimit-reserve)
	used := len(selected[current]) + reserve
	count := 1
	for i, line := range lines {
		if i != current && used+1+len(line) <= progressLimit {
			selected[i] = line
			used += 1 + len(line)
			count++
		}
	}
	var kept []string
	for _, line := range selected {
		if line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n") + fmt.Sprintf("\n… %d tasks omitted", len(lines)-count)
}

func (s *Server) publishProgress(tc TurnContext, progress *turnProgress, now time.Time, immediate bool) error {
	if !tc.Addressed {
		return nil
	}
	jid := returnTarget(tc, tc.ChatJID)
	if s.db.mutedGroup(tc.Folder) || !canShowProgress(s.deliver, jid) {
		slog.Debug("progress update dropped: no line can live here", "turn_id", tc.TurnID, "jid", jid)
		return nil
	}
	row, exists := s.db.LastStatusRow(jid, tc.TurnID)
	if exists && row.PlatformID != "" && row.Content == progressMark+progress.pendingText {
		if progress.lastPublished.IsZero() {
			progress.lastPublished = now
		}
		progress.pendingText = ""
		return nil
	}
	if exists && row.PlatformID == "" {
		return s.updateProgress(tc, jid, progress.pendingText)
	}
	if !immediate && !progressDue(progress, now) {
		return nil
	}
	progress.lastAttempt = now
	if err := s.updateProgress(tc, jid, progress.pendingText); err != nil {
		if errors.Is(err, chanlib.ErrPermanent) || errors.Is(err, chanlib.ErrInvalidRequest) || errors.Is(err, chanlib.ErrUnsupported) {
			progress.pendingText = ""
		}
		return err
	}
	row, exists = s.db.LastStatusRow(jid, tc.TurnID)
	if exists && row.PlatformID != "" && row.Content == progressMark+progress.pendingText {
		progress.lastPublished = now
		progress.pendingText = ""
	}
	return nil
}

func progressDue(progress *turnProgress, now time.Time) bool {
	return (progress.lastPublished.IsZero() || now.Sub(progress.lastPublished) >= progressInterval) &&
		(progress.lastAttempt.IsZero() || now.Sub(progress.lastAttempt) >= progressInterval)
}

func (s *Server) flushProgress(now time.Time) {
	if s == nil || s.db == nil {
		return
	}
	s.db.progress.Range(func(key, value any) bool {
		turnID := key.(string)
		unlock := lockTurn(turnID)
		defer unlock()
		current, ok := s.db.progress.Load(turnID)
		if !ok || current != value {
			return true
		}
		progress := value.(*turnProgress)
		if progress.pendingText == "" || !progressDue(progress, now) {
			return true
		}
		tc, ok := s.db.GetTurnContext(turnID)
		if !ok || !store.IsActiveTurnState(tc.State) || s.callbackClosed(tc) {
			return true
		}
		if err := s.publishProgress(tc, progress, now, false); err != nil {
			slog.Warn("progress flush failed", "turn_id", turnID, "err", err)
		}
		return true
	})
}

type turnEnd int

const (
	endDone turnEnd = iota
	endFailed
	endClosed
)

func (e turnEnd) mark() string {
	if e == endFailed {
		return failedMark
	}
	return doneMark
}

func canShowProgress(dl Deliverer, jid string) bool {
	return dl != nil && dl.HasCapability(jid, "edit") && dl.HasCapability(jid, "delete")
}

func (l *Loop) beginProgress(jid, topic string) {
	if l.deliver == nil {
		return
	}
	// Presence failure must not fail a turn.
	_ = l.deliver.Typing(jid, topic, true)
}

func (l *Loop) noteParked(chatJID string) {
	if l.deliver == nil {
		return
	}
	control, _, err := l.db.store().ReadTurnControl(context.Background())
	if err != nil || control.Holds(l.folderForJid(chatJID)) {
		return
	}
	msgs, err := l.db.NewMessagesForChat(chatJID, l.db.GetAgentCursor(chatJID), pollBatch)
	if err != nil {
		return
	}
	i := newestUserIdx(msgs)
	if i < 0 {
		return
	}
	if row := l.resolveBatch(chatJID, msgs).rows[i]; !row.ok || !row.Addressed {
		return
	}
	reply := replyChat(chatJID, msgs[i])
	topic := msgs[i].Topic
	if _, pin := l.db.StickyState(chatJID); pin != "" {
		topic = pin
	}
	l.waiting.Store(chatJID, presence{reply, topic})
	l.beginProgress(reply, topic)
}

func (s *Server) updateProgress(tc TurnContext, jid, text string) error {
	if !store.IsActiveTurnState(tc.State) {
		return nil
	}
	return applyStatus(s.db, s.deliver, tc, jid, turnStatus{phase: "progress", text: strings.TrimSpace(text)})
}

func finishTurn(db *DB, dl Deliverer, turnID string, end turnEnd) {
	unlock := lockTurn(turnID)
	defer unlock()
	finishTurnLocked(db, dl, turnID, end)
}

func finishTurnLocked(db *DB, dl Deliverer, turnID string, end turnEnd) {
	db.progress.Delete(turnID)
	if end == endClosed {
		if err := db.SetRunReturned(turnID); err != nil {
			slog.Error("finish turn without status", "turn_id", turnID, "err", err)
		}
		if err := db.SetTurnState(turnID, store.TurnDone); err != nil {
			slog.Error("finish turn without status", "turn_id", turnID, "err", err)
		}
		return
	}
	tc, ok := db.GetTurnContext(turnID)
	if !ok {
		return
	}
	committed, err := db.store().FinishTurnStatus(context.Background(), tc)
	if err != nil || !committed {
		slog.Error("persist turn completion", "turn_id", turnID, "err", err)
		return
	}
	if tc.StatusOwed == "final" || tc.StatusOwed == "stopped" {
		return
	}
	tc.State, tc.StatusOwed = store.TurnDone, "cleared"
	if err := endProgress(db, dl, turnID, end); err != nil {
		slog.Error("queue status cleanup", "turn_id", turnID, "err", err)
		return
	}
	if err := db.store().AcknowledgeTurnStatus(context.Background(), tc); err != nil {
		slog.Error("acknowledge status cleanup", "turn_id", turnID, "err", err)
	}
}

func (l *Loop) retryProgress(now time.Time, pending store.PendingMessage) bool {
	if pending.Verb != verbStatus {
		return false
	}
	unlock := lockTurn(pending.TurnID)
	defer unlock()
	current, ok, err := l.db.store().PendingDelivery(context.Background(), pending.Message)
	if err != nil {
		slog.Error("read status delivery", "err", err)
		return true
	}
	if !ok {
		return true
	}
	if current.StatusRevision == 0 {
		active, err := l.db.store().ActiveProgress(current.ChatJID, current.Topic, current.TurnID)
		if err != nil {
			slog.Error("read active status", "err", err)
			return true
		}
		if len(active) == 0 {
			if err := l.db.DeadLetter(current, 0); err != nil {
				slog.Error("retire status", "err", err)
			}
			return true
		}
		l.retryOutbound(now, current)
		return true
	}
	if now.Before(current.NextAttemptAt) {
		return true
	}
	if err := executeStatus(l.db, l.deliver, current); err != nil {
		slog.Warn("retry status delivery", "err", err)
	}
	return true
}

func endProgress(db *DB, dl Deliverer, turnID string, end turnEnd) error {
	tc, ok := db.GetTurnContext(turnID)
	if !ok {
		return fmt.Errorf("no turn context for %s", turnID)
	}
	jids, err := statusDestinations(db, tc)
	if err != nil {
		return err
	}
	if dl != nil {
		clearPresence(dl, tc.Topic, jids)
	}
	for _, jid := range jids {
		row, ok := db.LastStatusRow(jid, turnID)
		if !ok {
			continue
		}
		body := strings.TrimPrefix(row.Content, progressMark)
		if err := applyStatus(db, dl, tc, jid, turnStatus{phase: "cleared", text: body, end: end}); err != nil {
			return err
		}
	}
	return nil
}

func (l *Loop) pauseProgress(jid, topic, runID string) {
	if l.deliver == nil {
		return
	}
	clearPresence(l.deliver, topic, l.db.chatsOwnedBy(jid, runID))
}

// presence names one typing indicator: a chat and the topic (thread) inside it.
type presence struct{ jid, topic string }

// clearPresence turns off the indicators a turn owned. jids[0] is the turn's
// own chat and carries its topic; the other chats a run owed carry none.
func clearPresence(dl Deliverer, topic string, jids []string) {
	for i, jid := range jids {
		t := ""
		if i == 0 {
			t = topic
		}
		// Presence failure must not fail a turn.
		_ = dl.Typing(jid, t, false)
	}
}

type turnStatus struct {
	end   turnEnd
	phase string
	cause string
	retry int
	at    time.Time
	now   time.Time
	text  string
}

func renderTurnStatus(status turnStatus) string {
	switch status.phase {
	case "cleared":
		return status.end.mark() + status.text
	case "progress":
		return progressMark + status.text
	case "waiting":
		layout := time.TimeOnly
		if !status.now.IsZero() && status.at.UTC().Format(time.DateOnly) != status.now.UTC().Format(time.DateOnly) {
			layout = time.DateTime
		}
		return fmt.Sprintf("%s Retry %d at %s UTC.", retry.Notice(status.cause, retry.Decision{}), status.retry, status.at.UTC().Format(layout))
	case "running":
		return fmt.Sprintf("Retry %d is running.", status.retry)
	case "final":
		return retry.Notice(status.cause, retry.Decision{Stop: true})
	case "recovered":
		return "The request completed."
	case "stopped":
		return "Turn stopped."
	case "timeout":
		return retry.Notice("Time limit reached", retry.Decision{Stop: true})
	case "silent":
		return retry.Notice("Agent could not produce a reply", retry.Decision{Stop: true})
	case "setup":
		return retry.Notice("Agent setup needs attention", retry.Decision{Stop: true})
	default:
		return status.text
	}
}

func placeStatus(db *DB, dl Deliverer, tc TurnContext, jid, topic string) (deliveryPlace, error) {
	place, err := placeTurnDelivery(db, tc, jid, topic, true)
	if err == nil && place.threadRoot != "" && dl != nil && dl.HasCapability(place.jid, "thread_title") {
		place.threadRoot = ""
	}
	return place, err
}

func applyStatus(db *DB, dl Deliverer, tc TurnContext, jid string, status turnStatus) error {
	place, err := placeStatus(db, dl, tc, jid, "")
	if err != nil {
		return err
	}
	row, exists := db.LastStatusRow(place.jid, tc.TurnID)
	if exists && row.StatusPhase == "final" {
		return nil
	}
	if status.phase == "progress" && status.text == "" {
		return nil
	}
	if status.phase == "cleared" && (!exists || row.StatusPhase == "cleared") {
		return nil
	}
	if !exists {
		row = core.Message{ID: fmt.Sprintf("status-%x", sha256.Sum256([]byte(tc.TurnID+"\x00"+place.jid))), ChatJID: place.jid, Timestamp: time.Now(), Sender: tc.Folder, FromMe: true, BotMsg: true, Verb: verbStatus, TurnID: tc.TurnID, RoutedTo: tc.Folder, Topic: place.topic()}
	}
	if status.phase == "cleared" && status.text == "" {
		status.text = strings.TrimPrefix(row.Content, progressMark)
	}
	if jidScheme(place.jid) == "email" && exists {
		if status.phase == "waiting" || status.phase == "running" || status.phase == "progress" {
			return nil
		}
		if status.phase == "cleared" {
			status = turnStatus{phase: "recovered"}
		}
		if row.PlatformID == "" {
			if err := db.store().QueueStatus(context.Background(), row, renderTurnStatus(turnStatus{phase: "cleared", text: row.Content}), "cleared"); err != nil {
				return err
			}
			if err := flushStatus(db, dl, row); err != nil {
				return err
			}
		}
		row.ID = "final-" + row.ID
		row.Timestamp = time.Now()
		row.PlatformID = ""
		row.StatusRevision = 0
	}
	content := renderTurnStatus(status)
	phase := status.phase
	if phase == "timeout" || phase == "silent" || phase == "setup" || phase == "stopped" || phase == "recovered" {
		phase = "final"
	}
	if err := db.store().QueueStatus(context.Background(), row, content, phase); err != nil {
		return err
	}
	if !exists {
		if err := db.store().AddTurnStatusChat(context.Background(), tc.TurnID, place.jid); err != nil {
			return err
		}
	}
	if exists && row.PlatformID == "" && row.StatusRevision > 0 && row.StatusPhase != "cleared" && status.phase != "cleared" {
		return nil
	}
	err = flushStatus(db, dl, row)
	if err != nil && (status.phase != "progress" || row.PlatformID == "") {
		slog.Warn("status operation queued", "turn_id", tc.TurnID, "jid", place.jid, "err", err)
		return nil
	}
	return err
}

func flushStatus(db *DB, dl Deliverer, row core.Message) error {
	if dl == nil {
		return nil
	}
	pending, ok, err := db.store().PendingDelivery(context.Background(), row)
	if err != nil || !ok {
		return err
	}
	return executeStatus(db, dl, pending)
}

func executeStatus(db *DB, dl Deliverer, pending store.PendingMessage) error {
	row := pending.Message
	pid := ""
	var err error
	switch pending.Operation {
	case "edit":
		err = dl.Edit(row.ChatJID, row.PlatformID, row.Content, row.Topic)
	case "delete":
		if row.PlatformID != "" {
			err = dl.Delete(row.ChatJID, row.PlatformID, row.Topic)
		}
	default:
		place := deliveryPlace{jid: row.ChatJID, threadID: row.Topic}
		if tc, ok := db.GetTurnContext(row.TurnID); ok {
			place, err = placeStatus(db, dl, tc, row.ChatJID, row.Topic)
		}
		if err == nil {
			key := row.StatusSendKey
			if key == "" {
				key = row.ID
			}
			pid, err = db.sendOutbound(row.RoutedTo, func() (string, error) {
				return dl.Send(place.jid, row.Content, row.ReplyToID, place.threadID, place.threadRoot, key, "")
			})
		}
	}
	if err == nil {
		return db.MarkDelivered(row, pid)
	}
	if saveErr := db.store().FailStatus(context.Background(), pending, retry.FromError(err, time.Now())); saveErr != nil {
		return saveErr
	}
	return err
}

func (l *Loop) publishStatus(tc TurnContext, status turnStatus) error {
	unlock := lockTurn(tc.TurnID)
	defer unlock()
	return l.publishStatusLocked(tc, status)
}

func (l *Loop) publishStatusLocked(tc TurnContext, status turnStatus) error {
	l.db.progress.Delete(tc.TurnID)
	jids, err := statusDestinations(l.db, tc)
	if err != nil {
		return err
	}
	for _, jid := range jids {
		if err := applyStatus(l.db, l.deliver, tc, jid, status); err != nil {
			return err
		}
	}
	return nil
}

func turnFailureCause(out runedv1.RunOutcome, err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "Time limit reached"
	}
	if errors.Is(err, syscall.ENOSPC) {
		return "Server storage is full"
	}
	text := strings.ToLower(out.Error)
	switch {
	case strings.HasPrefix(text, "guest timed out"):
		return "Time limit reached"
	case strings.HasPrefix(text, "guest exited"), strings.HasPrefix(text, "guest ended without an exit frame"):
		return "Agent stopped unexpectedly"
	case strings.HasPrefix(text, "group ") && strings.Contains(text, "invalid group agent:"), strings.HasPrefix(text, "render"):
		return "Agent setup needs attention"
	case strings.HasPrefix(text, "virtiofsd "), strings.HasPrefix(text, "vm record:"), strings.HasPrefix(text, "qemu start:"), strings.HasPrefix(text, "prepare "):
		if strings.Contains(text, "no space left on device") {
			return "Server storage is full"
		}
		return "Agent could not start"
	default:
		return "Agent could not complete the request"
	}
}

func (l *Loop) publishOwedStatus(tc TurnContext) error {
	if tc.StatusOwed == "" {
		return nil
	}
	unlock := lockTurn(tc.TurnID)
	defer unlock()
	return l.publishOwedStatusLocked(tc)
}

func (l *Loop) publishOwedStatusLocked(tc TurnContext) error {
	current, ok, err := l.db.store().ReadTurnContext(context.Background(), tc.TurnID)
	if err != nil {
		return err
	}
	if !ok || current.AttemptID != tc.AttemptID || current.StatusOwed == "" {
		return nil
	}
	status := turnStatus{phase: current.StatusOwed, cause: current.FailureCause, retry: current.RetryCount, at: current.NextAttemptAt, now: l.q.now()}
	if current.State == store.TurnDone && (status.phase == "waiting" || status.phase == "running") {
		status.phase = "cleared"
	}
	if status.cause == "" {
		status.cause = "Agent could not complete the request"
	}
	if current.State == store.TurnRunning && current.AttemptID != "" && current.ProviderFailureAttempt == current.AttemptID {
		decision := retry.Next(current.RetryCount, retry.Failure{Kind: current.ProviderFailureKind, RetryAt: current.NextAttemptAt}, l.q.now(), time.Time{})
		status.at = decision.NextAt
		status.retry++
		if decision.Stop {
			status.phase = "final"
			status.retry = current.RetryCount
		}
	}
	if err := l.publishStatusLocked(current, status); err != nil {
		return err
	}
	return l.db.store().AcknowledgeTurnStatus(context.Background(), current)
}

func (l *Loop) recoverStatuses() {
	turns, err := l.db.store().OwedTurnStatuses(context.Background())
	if err != nil {
		slog.Error("read owed turn statuses", "err", err)
		return
	}
	for _, tc := range turns {
		if err := l.publishOwedStatus(tc); err != nil {
			slog.Warn("publish owed turn status", "turn_id", tc.TurnID, "err", err)
		}
	}
}

func statusDestinations(db *DB, tc TurnContext) ([]string, error) {
	jids := db.chatsOwnedBy(returnTarget(tc, tc.ChatJID), tc.RunID)
	if tc.RetryCount > 0 {
		fresh, _ := db.GetTurnContext(tc.TurnID)
		for _, jid := range fresh.StatusChats {
			if !slices.Contains(jids, jid) {
				jids = append(jids, jid)
			}
		}
	}
	return jids, nil
}

func hasStoppedStatus(db *DB, jid string, turnIDs []string) bool {
	for _, id := range turnIDs {
		row, ok := db.LastStatusRow(jid, id)
		if ok && row.StatusPhase == "final" && row.Content == renderTurnStatus(turnStatus{phase: "stopped"}) {
			return true
		}
	}
	return false
}
