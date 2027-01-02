package turn

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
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
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

const (
	VerbStatus       = "status"
	ProgressMark     = "⏳ "
	doneMark         = "✓ "
	failedMark       = "✗ "
	progressLimit    = 1999 - len(ProgressMark)
	ProgressInterval = 5 * time.Second
)

var progressMarkup = strings.NewReplacer("@", "＠", "*", "∗", "_", "＿", "`", "｀", "~", "～",
	"[", "［", "]", "］", "(", "（", ")", "）", "<", "＜", ">", "＞", "#", "＃", `\`, "＼")

func safeProgressText(text string) string {
	return progressMarkup.Replace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, text))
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

func (e *Engine) publishProgress(ch Channels, tc turns.TurnContext, progress *turnProgress, now time.Time, immediate bool) error {
	if !tc.Addressed {
		return nil
	}
	jid := ReturnTarget(tc, tc.ChatJID)
	if e.muted(tc.Folder) || !CanShowProgress(ch, jid) {
		slog.Debug("progress update dropped: no line can live here", "turn_id", tc.TurnID, "jid", jid)
		return nil
	}
	row, exists := messages.LastStatusRow(e.st, jid, tc.TurnID)
	if exists && row.PlatformID != "" && row.Content == ProgressMark+progress.pendingText {
		if progress.lastPublished.IsZero() {
			progress.lastPublished = now
		}
		progress.pendingText = ""
		return nil
	}
	if exists && row.PlatformID == "" {
		return e.updateProgress(ch, tc, jid, progress.pendingText)
	}
	if !immediate && !progressDue(progress, now) {
		return nil
	}
	progress.lastAttempt = now
	if err := e.updateProgress(ch, tc, jid, progress.pendingText); err != nil {
		if errors.Is(err, chanlib.ErrPermanent) || errors.Is(err, chanlib.ErrInvalidRequest) || errors.Is(err, chanlib.ErrUnsupported) {
			progress.pendingText = ""
		}
		return err
	}
	row, exists = messages.LastStatusRow(e.st, jid, tc.TurnID)
	if exists && row.PlatformID != "" && row.Content == ProgressMark+progress.pendingText {
		progress.lastPublished = now
		progress.pendingText = ""
	}
	return nil
}

func progressDue(progress *turnProgress, now time.Time) bool {
	return (progress.lastPublished.IsZero() || now.Sub(progress.lastPublished) >= ProgressInterval) &&
		(progress.lastAttempt.IsZero() || now.Sub(progress.lastAttempt) >= ProgressInterval)
}

func (e *Engine) FlushProgress(ch Channels, now time.Time) {
	e.progress.Range(func(key, value any) bool {
		turnID := key.(string)
		unlock := Lock(turnID)
		defer unlock()
		current, ok := e.progress.Load(turnID)
		if !ok || current != value {
			return true
		}
		progress := value.(*turnProgress)
		if progress.pendingText == "" || !progressDue(progress, now) {
			return true
		}
		tc, ok := turns.TurnContextOf(e.st, turnID)
		if !ok || !schema.IsActiveTurnState(tc.State) || CallbackClosed(tc) {
			return true
		}
		if err := e.publishProgress(ch, tc, progress, now, false); err != nil {
			slog.Warn("progress flush failed", "turn_id", turnID, "err", err)
		}
		return true
	})
}

// End is how a turn's status line ends: done, failed, or closed with no line.
type End int

const (
	EndDone End = iota
	EndFailed
	EndClosed
)

func (e End) mark() string {
	if e == EndFailed {
		return failedMark
	}
	return doneMark
}

func CanShowProgress(ch Channels, jid string) bool {
	return ch != nil && HasCap(ch, jid, "edit") && HasCap(ch, jid, "delete")
}

func (e *Engine) updateProgress(ch Channels, tc turns.TurnContext, jid, text string) error {
	if !schema.IsActiveTurnState(tc.State) {
		return nil
	}
	return e.ApplyStatus(ch, tc, jid, Status{Phase: "progress", Text: strings.TrimSpace(text)})
}

func (e *Engine) FinishTurn(ch Channels, turnID string, end End) {
	unlock := Lock(turnID)
	defer unlock()
	e.FinishTurnLocked(ch, turnID, end)
}

func (e *Engine) FinishTurnLocked(ch Channels, turnID string, end End) {
	e.progress.Delete(turnID)
	if end == EndClosed {
		if err := turns.SetRunReturned(e.st, turnID, ""); err != nil {
			slog.Error("finish turn without status", "turn_id", turnID, "err", err)
		}
		if err := turns.SetTurnState(e.st, turnID, schema.TurnDone); err != nil {
			slog.Error("finish turn without status", "turn_id", turnID, "err", err)
		}
		return
	}
	tc, ok := turns.TurnContextOf(e.st, turnID)
	if !ok {
		return
	}
	committed, err := turns.FinishTurnStatus(context.Background(), e.st, tc)
	if err != nil || !committed {
		slog.Error("persist turn completion", "turn_id", turnID, "err", err)
		return
	}
	if end == EndFailed {
		e.recordFailedTask(tc)
	}
	if tc.StatusOwed == "final" || tc.StatusOwed == "stopped" {
		return
	}
	tc.State, tc.StatusOwed = schema.TurnDone, "cleared"
	if err := e.endProgress(ch, turnID, end); err != nil {
		slog.Error("queue status cleanup", "turn_id", turnID, "err", err)
		return
	}
	if err := turns.AcknowledgeTurnStatus(context.Background(), e.st, tc); err != nil {
		slog.Error("acknowledge status cleanup", "turn_id", turnID, "err", err)
	}
}

func (e *Engine) RetryProgress(now time.Time, pending feeds.PendingMessage) bool {
	if pending.Verb != VerbStatus {
		return false
	}
	unlock := Lock(pending.TurnID)
	defer unlock()
	current, ok, err := feeds.PendingDelivery(context.Background(), e.st, pending.Message)
	if err != nil {
		slog.Error("read status delivery", "err", err)
		return true
	}
	if !ok {
		return true
	}
	if current.StatusRevision == 0 {
		active, err := messages.ActiveProgress(e.st, current.ChatJID, current.Topic, current.TurnID)
		if err != nil {
			slog.Error("read active status", "err", err)
			return true
		}
		if len(active) == 0 {
			if err := feeds.DeadLetter(context.Background(), e.st, current, 0); err != nil {
				slog.Error("retire status", "err", err)
			}
			return true
		}
		e.host.RetryOutbound(now, current)
		return true
	}
	if now.Before(current.NextAttemptAt) {
		return true
	}
	if err := e.ExecuteStatus(e.host.Channels(), current); err != nil {
		slog.Warn("retry status delivery", "err", err)
	}
	return true
}

func (e *Engine) endProgress(ch Channels, turnID string, end End) error {
	tc, ok := turns.TurnContextOf(e.st, turnID)
	if !ok {
		return fmt.Errorf("no turn context for %s", turnID)
	}
	jid := ReturnTarget(tc, tc.ChatJID)
	if ch != nil {
		clearPresence(ch, tc.Topic, []string{jid})
	}
	row, ok := messages.LastStatusRow(e.st, jid, turnID)
	if !ok {
		return nil
	}
	body := strings.TrimPrefix(row.Content, ProgressMark)
	return e.ApplyStatus(ch, tc, jid, Status{Phase: "cleared", Text: body, End: end})
}

// BeginProgress turns on jid's typing indicator in topic.
func (e *Engine) BeginProgress(jid, topic string) {
	if ch := e.host.Channels(); ch != nil {
		Typing(ch, jid, topic, true)
	}
}

// NoteParked shows typing for an addressed chat that waits behind another run,
// unless the breaker holds its folder.
func (e *Engine) NoteParked(folder, chatJID, reply, topic string) {
	if e.host.Channels() == nil {
		return
	}
	control, _, err := turns.ReadTurnControl(context.Background(), e.st)
	if err != nil || control.Holds(folder) {
		return
	}
	e.waiting.Store(chatJID, presence{reply, topic})
	e.BeginProgress(reply, topic)
}

// ForgetParked drops a chat's parked presence; a starting run owns the typing.
func (e *Engine) ForgetParked(chatJID string) { e.waiting.Delete(chatJID) }

// EndParked drops a chat's parked presence and turns its typing off.
func (e *Engine) EndParked(chatJID string) {
	if reply, ok := e.waiting.LoadAndDelete(chatJID); ok {
		p := reply.(presence)
		e.PauseProgress(p.jid, p.topic)
	}
}

// PauseProgress turns off jid's typing indicator in topic.
func (e *Engine) PauseProgress(jid, topic string) {
	if ch := e.host.Channels(); ch != nil {
		clearPresence(ch, topic, []string{jid})
	}
}

// presence names one typing indicator: a chat and the topic (thread) inside it.
type presence struct{ jid, topic string }

// clearPresence turns off the indicators a turn owned. jids[0] is the turn's
// own chat and carries its topic; the other chats a run owed carry none.
func clearPresence(ch Channels, topic string, jids []string) {
	for i, jid := range jids {
		t := ""
		if i == 0 {
			t = topic
		}
		Typing(ch, jid, t, false)
	}
}

// Status is one state of a turn's status line; RenderStatus gives its text.
type Status struct {
	End   End
	Phase string
	Cause string
	Retry int
	At    time.Time
	Now   time.Time
	Text  string
}

func RenderStatus(status Status) string {
	switch status.Phase {
	case "cleared":
		return status.End.mark() + status.Text
	case "progress":
		return ProgressMark + status.Text
	case "waiting":
		layout := time.TimeOnly
		if !status.Now.IsZero() && status.At.UTC().Format(time.DateOnly) != status.Now.UTC().Format(time.DateOnly) {
			layout = time.DateTime
		}
		return fmt.Sprintf("%s Retry %d at %s UTC.", retry.Notice(status.Cause, retry.Decision{}), status.Retry, status.At.UTC().Format(layout))
	case "running":
		return fmt.Sprintf("Retry %d is running.", status.Retry)
	case "final":
		return retry.Notice(status.Cause, retry.Decision{Stop: true})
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
		return status.Text
	}
}

func (e *Engine) placeStatus(ch Channels, tc turns.TurnContext, jid, topic string) (DeliveryPlace, error) {
	place, err := PlaceDelivery(e.st, tc, jid, topic, true)
	if err == nil && place.ThreadRoot != "" && ch != nil && HasCap(ch, place.JID, "thread_title") {
		place.ThreadRoot = ""
	}
	return place, err
}

func (e *Engine) ApplyStatus(ch Channels, tc turns.TurnContext, jid string, status Status) error {
	place, err := e.placeStatus(ch, tc, jid, "")
	if err != nil {
		return err
	}
	if core.JidPlatform(place.JID) == "" {
		return nil
	}
	row, exists := messages.LastStatusRow(e.st, place.JID, tc.TurnID)
	if exists && row.StatusPhase == "final" {
		return nil
	}
	if status.Phase == "progress" && status.Text == "" {
		return nil
	}
	if status.Phase == "cleared" && (!exists || row.StatusPhase == "cleared") {
		return nil
	}
	if !exists && tc.ReturnTo == "" && inAnotherWorld(e.st, tc.Folder, place.JID) {
		slog.Warn("status line withheld: the chat belongs to another world",
			"turn_id", tc.TurnID, "folder", tc.Folder, "jid", place.JID, "phase", status.Phase)
		return nil
	}
	if !exists {
		row = core.Message{ID: fmt.Sprintf("status-%x", sha256.Sum256([]byte(tc.TurnID+"\x00"+place.JID))), ChatJID: place.JID, Timestamp: time.Now(), Sender: tc.Folder, FromMe: true, BotMsg: true, Verb: VerbStatus, TurnID: tc.TurnID, RoutedTo: tc.Folder, Topic: place.Topic()}
	}
	if status.Phase == "cleared" && status.Text == "" {
		status.Text = strings.TrimPrefix(row.Content, ProgressMark)
	}
	if JIDScheme(place.JID) == "email" && exists {
		if status.Phase == "waiting" || status.Phase == "running" || status.Phase == "progress" {
			return nil
		}
		if status.Phase == "cleared" {
			status = Status{Phase: "recovered"}
		}
		if row.PlatformID == "" {
			if err := feeds.QueueStatus(context.Background(), e.st, row, RenderStatus(Status{Phase: "cleared", Text: row.Content}), "cleared"); err != nil {
				return err
			}
			if err := e.flushStatus(ch, row); err != nil {
				return err
			}
		}
		row.ID = "final-" + row.ID
		row.Timestamp = time.Now()
		row.PlatformID = ""
		row.StatusRevision = 0
	}
	content := RenderStatus(status)
	phase := status.Phase
	if phase == "timeout" || phase == "silent" || phase == "setup" || phase == "stopped" || phase == "recovered" {
		phase = "final"
	}
	if err := feeds.QueueStatus(context.Background(), e.st, row, content, phase); err != nil {
		return err
	}
	if exists && row.PlatformID == "" && row.StatusRevision > 0 && row.StatusPhase != "cleared" && status.Phase != "cleared" {
		return nil
	}
	err = e.flushStatus(ch, row)
	if err != nil && (status.Phase != "progress" || row.PlatformID == "") {
		slog.Warn("status operation queued", "turn_id", tc.TurnID, "jid", place.JID, "err", err)
		return nil
	}
	return err
}

func (e *Engine) flushStatus(ch Channels, row core.Message) error {
	if ch == nil {
		return nil
	}
	pending, ok, err := feeds.PendingDelivery(context.Background(), e.st, row)
	if err != nil || !ok {
		return err
	}
	return e.ExecuteStatus(ch, pending)
}

// ExecuteStatus runs one pending status operation through ch: a send, an edit
// or a delete; a failure is recorded on the row for its retry.
func (e *Engine) ExecuteStatus(ch Channels, pending feeds.PendingMessage) error {
	row := pending.Message
	pid := ""
	var err error
	switch pending.Operation {
	case "edit":
		var c Channel
		if c, err = ChannelOf(ch, row.ChatJID); err == nil {
			err = c.Edit(context.Background(), row.ChatJID, row.PlatformID, row.Content, row.Topic)
		}
	case "delete":
		if row.PlatformID != "" {
			var c Channel
			if c, err = ChannelOf(ch, row.ChatJID); err == nil {
				err = c.Delete(context.Background(), row.ChatJID, row.PlatformID, row.Topic)
			}
		}
	default:
		place := DeliveryPlace{JID: row.ChatJID, ThreadID: row.Topic}
		if tc, ok := turns.TurnContextOf(e.st, row.TurnID); ok {
			place, err = e.placeStatus(ch, tc, row.ChatJID, row.Topic)
		}
		if err == nil {
			key := row.StatusSendKey
			if key == "" {
				key = row.ID
			}
			pid, err = e.SendOutbound(row.RoutedTo, func() (string, error) {
				return SendText(ch, place.JID, row.Content, row.ReplyToID, place.ThreadID, place.ThreadRoot, key, "")
			})
		}
	}
	if err == nil {
		return feeds.MarkDelivered(context.Background(), e.st, row, pid)
	}
	if saveErr := feeds.FailStatus(context.Background(), e.st, pending, retry.FromError(err, time.Now())); saveErr != nil {
		return saveErr
	}
	return err
}

func (e *Engine) PublishStatus(tc turns.TurnContext, status Status) error {
	unlock := Lock(tc.TurnID)
	defer unlock()
	return e.publishStatusLocked(tc, status)
}

func (e *Engine) publishStatusLocked(tc turns.TurnContext, status Status) error {
	e.progress.Delete(tc.TurnID)
	return e.ApplyStatus(e.host.Channels(), tc, ReturnTarget(tc, tc.ChatJID), status)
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
	case strings.HasPrefix(text, "guest killed: out of memory"):
		return "Agent ran out of memory"
	case strings.HasPrefix(text, "guest exited"):
		return "Agent stopped unexpectedly"
	case strings.HasPrefix(text, "group ") && strings.Contains(text, "invalid group agent:"), strings.HasPrefix(text, "render"):
		return "Agent setup needs attention"
	case strings.HasPrefix(text, "stage "):
		if strings.Contains(text, "no space left on device") {
			return "Server storage is full"
		}
		return "Agent could not start"
	default:
		return "Agent could not complete the request"
	}
}

func (e *Engine) PublishOwedStatus(tc turns.TurnContext) error {
	if tc.StatusOwed == "" {
		return nil
	}
	unlock := Lock(tc.TurnID)
	defer unlock()
	return e.PublishOwedStatusLocked(tc)
}

func (e *Engine) PublishOwedStatusLocked(tc turns.TurnContext) error {
	current, ok, err := turns.ReadTurnContext(context.Background(), e.st, tc.TurnID)
	if err != nil {
		return err
	}
	if !ok || current.AttemptID != tc.AttemptID || current.StatusOwed == "" {
		return nil
	}
	status := Status{Phase: current.StatusOwed, Cause: current.FailureCause, Retry: current.RetryCount, At: current.NextAttemptAt, Now: e.now()}
	if current.State == schema.TurnDone && (status.Phase == "waiting" || status.Phase == "running") {
		status.Phase = "cleared"
	}
	if status.Cause == "" {
		status.Cause = "Agent could not complete the request"
	}
	if current.State == schema.TurnRunning && current.AttemptID != "" && current.ProviderFailureAttempt == current.AttemptID {
		decision := retry.Next(current.RetryCount, retry.Failure{Kind: current.ProviderFailureKind, RetryAt: current.NextAttemptAt}, e.now(), time.Time{})
		status.At = decision.NextAt
		status.Retry++
		if decision.Stop {
			status.Phase = "final"
			status.Retry = current.RetryCount
		}
	}
	if err := e.publishStatusLocked(current, status); err != nil {
		return err
	}
	return turns.AcknowledgeTurnStatus(context.Background(), e.st, current)
}

func (e *Engine) RecoverStatuses() {
	turns, err := turns.OwedTurnStatuses(context.Background(), e.st)
	if err != nil {
		slog.Error("read owed turn statuses", "err", err)
		return
	}
	for _, tc := range turns {
		if err := e.PublishOwedStatus(tc); err != nil {
			slog.Warn("publish owed turn status", "turn_id", tc.TurnID, "err", err)
		}
	}
}

func HasStoppedStatus(st *store.Store, jid string, turnIDs []string) bool {
	for _, id := range turnIDs {
		row, ok := messages.LastStatusRow(st, jid, id)
		if ok && row.StatusPhase == "final" && row.Content == RenderStatus(Status{Phase: "stopped"}) {
			return true
		}
	}
	return false
}
