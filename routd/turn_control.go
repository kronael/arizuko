package routd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

const deferredWorkPrefix = "\x00turn:"

var errTurnBlocked = errors.New("instance execution paused")

type turnDecision struct {
	retry bool
	trip  bool
	cause string
}

type turnWork struct {
	probe     *turns.TurnControlState
	successor bool
	held      turns.TurnControlState
}

func (q *turnControl) savePending(l *Loop, tc TurnContext, input, ambient []core.Message) error {
	var err error
	tc.InputKeys, err = turnMessageKeys(input)
	if err != nil {
		return err
	}
	tc.AmbientKeys, err = turnMessageKeys(ambient)
	if err != nil {
		return err
	}
	tc.NextAttemptAt = q.now()
	ctx := context.Background()
	prior, exists, err := turns.ReadTurnContext(ctx, l.db.Store, tc.TurnID)
	if err != nil {
		return err
	}
	if exists && prior.State == schema.TurnRunning {
		return fmt.Errorf("turn %s still owns execution", tc.TurnID)
	}
	ok, err := turns.SavePendingTurn(ctx, l.db.Store, tc, l.db.GetAgentCursor(tc.ChatJID))
	if err != nil || !ok {
		return fmt.Errorf("save pending turn %s refused: %v", tc.TurnID, err)
	}
	return nil
}

func (q *turnControl) cancel(l *Loop, folder string) ([]string, error) {
	unlock := lockTurn("\x00checkpoint:" + folder)
	defer unlock()
	var canceled []string
	running, err := turns.RunningTurns(l.db.Store)
	if err != nil {
		return canceled, err
	}
	q.mu.Lock()
	var activeIDs []string
	for _, r := range q.reservations {
		if r.folder == folder {
			activeIDs = append(activeIDs, r.turnID)
		}
	}
	q.mu.Unlock()
	for _, activeID := range activeIDs {
		active, ok := turns.TurnContextOf(l.db.Store, activeID)
		if ok && active.Folder == folder && active.State == schema.TurnDone && !active.RunReturned &&
			!slices.ContainsFunc(running, func(tc TurnContext) bool { return tc.TurnID == activeID }) {
			running = append(running, active)
		}
	}
	for _, tc := range running {
		if tc.Folder != folder {
			continue
		}
		for tc.State != schema.TurnDone || !tc.RunReturned {
			before, exists, err := turns.ReadTurnControl(context.Background(), l.db.Store)
			if err != nil {
				return canceled, err
			}
			var prior, after *turns.TurnControlState
			if exists {
				prior = &before
				if before.ProbeTurnID == tc.TurnID {
					next := before
					next.Phase, next.Episode = "open", randHex(16)
					next.ProbeTurnID, next.ProbeAttemptID = "", ""
					after = &next
				}
			}
			tc.StatusOwed = "stopped"
			tc.FailureCause = ""
			ok, err := turns.FinishControlledTurn(context.Background(), l.db.Store, tc, prior, after)
			if err != nil {
				return canceled, err
			}
			current, exists := turns.TurnContextOf(l.db.Store, tc.TurnID)
			if ok || !exists {
				if ok {
					canceled = append(canceled, current.TurnID)
					if err := l.publishOwedStatus(current); err != nil {
						return canceled, err
					}
				}
				break
			}
			tc = current
		}
	}
	return canceled, nil
}

func (q *turnControl) admit(l *Loop, tc TurnContext, admission *turns.TurnAdmission, saved *TurnContext) (turnWork, bool, error) {
	ctx := context.Background()
	prior, priorExists, err := turns.ReadTurnContext(ctx, l.db.Store, tc.TurnID)
	if err != nil {
		return turnWork{}, false, err
	}
	if priorExists && prior.State == schema.TurnDone {
		return turnWork{}, false, nil
	}
	before, exists, err := turns.ReadTurnControl(ctx, l.db.Store)
	if err != nil {
		return turnWork{}, false, err
	}
	admission.Controlled = true
	if exists {
		admission.ControlBefore = &before
	}
	work := turnWork{}
	if before.Holds(tc.Folder) {
		work.held = before
		if before.Phase != "open" || q.now().Before(before.NextProbeAt) {
			return work, false, errTurnBlocked
		}
		var owner TurnContext
		var ok bool
		if before.ProbeTurnID != "" {
			owner, ok, err = turns.ReadTurnContext(ctx, l.db.Store, before.ProbeTurnID)
			if err != nil {
				return work, false, err
			}
		}
		if ok && owner.State == schema.TurnRunning {
			return work, false, errTurnBlocked
		}
		// Under a breaker that holds every folder, the folder of a due probe
		// owner probes first. The folder's own input order, checked before
		// admission, picks the turn.
		ownerIsDue := ok && owner.State == schema.TurnPendingRetry &&
			l.db.GroupExists(owner.Folder) && !q.now().Before(owner.NextAttemptAt)
		if before.Folder == "" && ownerIsDue && owner.Folder != tc.Folder {
			return work, false, errTurnBlocked
		}
		after := before
		after.Phase, after.ProbeTurnID, after.ProbeAttemptID = "probe", tc.TurnID, admission.AttemptID
		after.Successor = before.Successor || before.ProbeTurnID != tc.TurnID
		admission.ControlAfter = &after
		work.probe, work.successor = &after, after.Successor
	}
	if saved != nil {
		ok, err := turns.ClaimControlledTurn(ctx, l.db.Store, *saved, admission, q.now())
		return work, ok, err
	}
	ok, err := turns.OpenTurnContext(l.db.Store, tc.TurnID, tc.Folder, tc.Topic, tc.ChatJID, tc.Trigger, tc.ReturnTo, admission)
	return work, ok, err
}

func classifyTurn(out runedv1.RunOutcome, err error, result turns.TurnInfo, replied bool) turnDecision {
	if out.Busy && err == nil {
		return turnDecision{retry: !replied && (result.Status == "pending" || result.Status == "")}
	}
	if errors.Is(err, context.Canceled) {
		return turnDecision{}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return turnDecision{trip: true, cause: "Time limit reached"}
	}
	if err == nil && out.Outcome != runedv1.OutcomeError {
		return turnDecision{}
	}
	return turnDecision{trip: true, cause: turnFailureCause(out, err),
		retry: !out.Terminal && !replied && (result.Status == "pending" || result.Status == "")}
}

func (q *turnControl) complete(l *Loop, tc TurnContext, out runedv1.RunOutcome, runErr error, work turnWork) (bool, error) {
	result, err := turns.GetTurnResult(l.db.Store, tc.Folder, tc.TurnID)
	if err != nil {
		return false, err
	}
	ceiling := out.TimedOut || errors.Is(runErr, context.DeadlineExceeded)
	provider := tc.AttemptID != "" && tc.ProviderFailureAttempt == tc.AttemptID
	checkpoint := result.Status == "checkpoint" ||
		ceiling && result.Status != "success" && result.Status != "refused" && result.Status != "budget"
	if checkpoint && !provider {
		if result.Status == "pending" || result.Status == "" {
			sessionID := tc.SessionID
			if !core.IsIsolatedSender(tc.Trigger) {
				sessionID = l.db.SessionID(tc.Folder, tc.Topic)
			}
			if _, err := turns.RecordTurnResult(l.db.Store, tc.Folder, tc.TurnID, sessionID, "checkpoint", "", turns.TurnUsage{}); err != nil {
				return false, err
			}
		}
		if work.probe != nil {
			closed := turns.TurnControlState{Phase: "closed", Episode: work.probe.Episode}
			// A refused close leaves the newer control generation in place.
			if _, err := turns.WriteTurnControl(context.Background(), l.db.Store, work.probe, closed); err != nil {
				return false, err
			}
		}
		return true, l.continueTurn(tc)
	}
	if tc.State == schema.TurnDone && tc.RunReturned && result.Status == "pending" {
		return false, nil
	}
	replied := messages.TurnHasBotReply(l.db.Store, returnTarget(tc, tc.ChatJID), tc.TurnID)
	providerOut := out
	if provider {
		providerOut.Outcome = runedv1.OutcomeError
	}
	decision := classifyTurn(providerOut, runErr, result, replied)
	if work.probe != nil && runErr == nil && providerOut.Outcome == runedv1.OutcomeOK &&
		result.Status == "pending" && !replied {
		decision = turnDecision{trip: true, cause: "Agent could not complete the request"}
	}
	if provider && decision.trip && !errors.Is(runErr, context.DeadlineExceeded) {
		decision.cause = "Model unavailable"
	}
	failure := retry.FromError(runErr, q.now())
	if provider {
		failure = retry.Failure{Kind: tc.ProviderFailureKind, RetryAt: tc.NextAttemptAt}
	} else {
		if runErr == nil && out.Outcome == runedv1.OutcomeError && !out.Terminal {
			failure.Kind = "transient"
		}
		failure.RetryAt = maxTime(failure.RetryAt, tc.NextAttemptAt)
	}
	retryDecision := retry.Next(tc.RetryCount, failure, q.now(), time.Time{})
	shouldRetry := decision.retry && tc.State == schema.TurnRunning && !retryDecision.Stop
	resetAt := tc.NextAttemptAt
	tc.NextAttemptAt = retryDecision.NextAt
	if work.successor {
		tc.NextAttemptAt = maxTime(tc.NextAttemptAt, q.now().Add(time.Hour))
	}
	tc.FailureCause = decision.cause
	if out.Busy && runErr == nil && retryDecision.Stop {
		tc.FailureCause = "Execution capacity unavailable"
	}
	for {
		before, exists, err := turns.ReadTurnControl(context.Background(), l.db.Store)
		if err != nil {
			return false, err
		}
		var prior, after *turns.TurnControlState
		if exists {
			prior = &before
		}
		owned := before.ProbeTurnID == tc.TurnID &&
			(before.ProbeAttemptID == tc.AttemptID || before.ProbeAttemptID == "")
		if provider && decision.trip {
			next := before
			next.Episode = randHex(16)
			opens := !exists || before.Phase == "closed"
			if opens {
				next.Folder = tc.Folder
			}
			if opens || owned {
				next.Phase, next.ProbeTurnID, next.ProbeAttemptID = "open", "", ""
				next.NextProbeAt = maxTime(resetAt, q.now().Add(time.Hour))
				if opens && !decision.retry {
					first := retry.Next(0, retry.Failure{Kind: "transient"}, q.now(), time.Time{})
					next.NextProbeAt = maxTime(resetAt, first.NextAt)
				}
				if shouldRetry {
					next.NextProbeAt = tc.NextAttemptAt
					if !work.successor {
						next.ProbeTurnID = tc.TurnID
					}
				}
			}
			after = &next
		} else if owned && before.Reason == "" {
			after = &turns.TurnControlState{Phase: "closed", Episode: before.Episode}
		} else if owned && work.probe != nil {
			next := before
			next.Phase, next.ProbeAttemptID = "open", ""
			if out.Busy {
				if shouldRetry {
					next.NextProbeAt = tc.NextAttemptAt
				} else {
					next.ProbeTurnID = ""
					next.NextProbeAt = q.now().Add(time.Hour)
				}
			}
			if before.Episode != work.probe.Episode {
				next = before
			}
			if before.Episode == work.probe.Episode && runErr == nil && !decision.trip &&
				(out.Outcome == runedv1.OutcomeOK || out.Outcome == runedv1.OutcomeSilent) {
				next = turns.TurnControlState{Phase: "closed", Episode: before.Episode}
			}
			after = &next
		}
		var ok bool
		if shouldRetry {
			ok, err = turns.DeferTurn(context.Background(), l.db.Store, turns.DeferredTurn{Turn: tc,
				PriorCursor: l.db.GetAgentCursor(tc.ChatJID), ControlBefore: prior, ControlAfter: after})
		} else if (after != nil || tc.FailureCause != "") && (tc.State == schema.TurnRunning || tc.State == schema.TurnPendingRetry) {
			ok, err = turns.FinishControlledTurn(context.Background(), l.db.Store, tc, prior, after)
		} else if after != nil && provider && decision.trip {
			ok, err = turns.RecordControlledStatus(context.Background(), l.db.Store, tc, prior, *after)
		} else if after != nil {
			ok, err = turns.WriteTurnControl(context.Background(), l.db.Store, prior, *after)
		} else {
			return false, nil
		}
		if err != nil || ok {
			if ok {
				current, _ := turns.TurnContextOf(l.db.Store, tc.TurnID)
				if statusErr := l.publishOwedStatus(current); err == nil {
					err = statusErr
				}
			}
			return shouldRetry && ok, err
		}
		current, ok := turns.TurnContextOf(l.db.Store, tc.TurnID)
		if !ok || current.State != tc.State || current.AttemptID != tc.AttemptID {
			return false, fmt.Errorf("complete turn %s refused", tc.TurnID)
		}
	}
}

func (q *turnControl) refuse(l *Loop, tc TurnContext, reason string, reset time.Time) error {
	ctx := context.Background()
	now := q.now()
	if !retry.IsProviderReason(reason) {
		reason = "unknown"
	}
	failure := retry.ProviderFailure(reason, reset, now)
	for {
		current, ok, err := turns.ReadTurnContext(ctx, l.db.Store, tc.TurnID)
		if err != nil {
			return err
		}
		if !ok || !l.db.GroupExists(tc.Folder) || current.AttemptID != tc.AttemptID || current.RunReturned ||
			current.State != schema.TurnRunning || current.ProviderFailureAttempt == tc.AttemptID {
			return fmt.Errorf("turn attempt is closed")
		}
		before, exists, err := turns.ReadTurnControl(ctx, l.db.Store)
		if err != nil {
			return err
		}
		var prior *turns.TurnControlState
		if exists {
			prior = &before
		}
		current.FailureCause = "Model unavailable"
		current.NextAttemptAt = failure.RetryAt
		current.ProviderFailureKind = failure.Kind
		held := ""
		if !failure.RetryAt.IsZero() {
			held = tc.Folder
		}
		owned := before.ProbeTurnID == tc.TurnID && before.ProbeAttemptID == tc.AttemptID
		after := before
		switch {
		case !exists || before.Phase == "closed" || owned || (held == "" && before.Folder != ""):
			decision := retry.Next(current.RetryCount, failure, now, time.Time{})
			nextProbe := decision.NextAt
			if decision.Stop {
				nextProbe = maxTime(failure.RetryAt, now.Add(time.Hour))
			}
			after = turns.TurnControlState{Phase: "open", Episode: randHex(16), Folder: held, Reason: reason,
				NextProbeAt: nextProbe, ProbeTurnID: tc.TurnID, ProbeAttemptID: tc.AttemptID,
				Successor: owned && before.Successor}
		case held == "":
			after.Episode, after.Reason = randHex(16), reason
		}
		ok, err = turns.RecordControlledProviderFailure(ctx, l.db.Store, current, prior, &after)
		if err != nil || ok {
			return err
		}
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

func (q *turnControl) rearm(l *Loop, probe turns.TurnControlState) error {
	after := probe
	after.Phase, after.ProbeAttemptID = "open", ""
	// A refused rearm leaves the newer control generation pending.
	_, err := turns.WriteTurnControl(context.Background(), l.db.Store, &probe, after)
	return err
}

func (q *turnControl) interrupt(l *Loop, tc TurnContext, expected ...turns.TurnControlState) (turns.TurnControlState, error) {
	before, exists, err := turns.ReadTurnControl(context.Background(), l.db.Store)
	if err != nil {
		return turns.TurnControlState{}, err
	}
	if len(expected) > 0 && (!exists || before != expected[0]) {
		return turns.TurnControlState{}, schema.ErrRefused
	}
	after := before
	var prior *turns.TurnControlState
	if exists {
		prior = &before
	}
	if !exists || before.Phase == "closed" {
		after = turns.TurnControlState{Folder: tc.Folder, NextProbeAt: q.now().Add(time.Hour),
			ProbeTurnID: tc.TurnID, ProbeAttemptID: tc.AttemptID}
	}
	after.Phase, after.Episode = "probe", randHex(16)
	ok, err := turns.InterruptTurn(context.Background(), l.db.Store, tc, prior, after)
	if err == nil && !ok {
		err = schema.ErrRefused
	}
	return after, err
}

func (q *turnControl) tick(l *Loop) {
	if err := q.recover(l, false); err != nil {
		slog.Error("recover deferred turns", "err", err)
	}
	deferred, err := turns.DeferredTurns(context.Background(), l.db.Store, q.now())
	if err != nil {
		slog.Error("select deferred turns", "err", err)
		return
	}
	for _, tc := range deferred {
		if tc.State != schema.TurnPendingRetry || q.now().Before(tc.NextAttemptAt) {
			continue
		}
		l.Enqueue(deferredWorkPrefix + tc.TurnID)
	}
}

func (q *turnControl) wakeRefused() {
	var refused []string
	q.mu.Lock()
	for jid, s := range q.groups {
		if s.refused || s.candidate {
			refused = append(refused, jid)
		}
	}
	q.mu.Unlock()
	for _, jid := range refused {
		q.EnqueueMessageCheck(jid)
	}
}

func (l *Loop) replay(turnID string) error {
	ctx := context.Background()
	tc, ok, err := turns.ReadTurnContext(ctx, l.db.Store, turnID)
	if err != nil || !ok || tc.State != schema.TurnPendingRetry || l.q.now().Before(tc.NextAttemptAt) {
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
	mark, err := l.runBoundTurn(tc.Folder, tc.Topic, tc.ChatJID,
		tc.TurnID, tc.Addressed, trigger, ambient, &tc)
	if errors.Is(err, errModelInputOrder) || errors.Is(err, errTurnBlocked) {
		return nil
	}
	if err == nil && mark != "" {
		l.advanceObserved(tc.Folder, []observedAdvance{{topic: tc.Topic, ts: mark}})
	}
	return err
}

func (q *turnControl) recover(l *Loop, startup bool) error {
	ctx := context.Background()
	work, err := l.db.DueWork(ctx, "control", q.now())
	if err != nil || !startup && len(work) == 0 {
		return err
	}
	var live []TurnContext
	if startup {
		live, err = turns.RunningTurns(l.db.Store)
	} else {
		live, err = turns.RecoverableTurns(context.Background(), l.db.Store)
	}
	if err != nil {
		return err
	}
	control, _, err := turns.ReadTurnControl(context.Background(), l.db.Store)
	if err != nil {
		return err
	}
	if control.Phase == "probe" && control.ProbeAttemptID != "" {
		probe, ok, err := turns.ReadTurnContext(ctx, l.db.Store, control.ProbeTurnID)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("interrupted probe has no turn %s", control.ProbeTurnID)
		}
		if !slices.ContainsFunc(live, func(tc TurnContext) bool { return tc.TurnID == probe.TurnID }) {
			live = append(live, probe)
		}
	}
	blocked := false
	recovery := control
	for _, tc := range live {
		isProbe := control.Phase == "probe" && control.ProbeTurnID == tc.TurnID && control.ProbeAttemptID == tc.AttemptID
		if !isProbe && (tc.State != schema.TurnRunning ||
			(!tc.RunReturned && (!startup || len(tc.InputKeys) == 0))) {
			continue
		}
		if isProbe && tc.State == schema.TurnPendingRetry {
			if err := q.rearm(l, control); err != nil {
				return err
			}
			recovery.Phase = "open"
			continue
		}
		ok, err := q.WithIdleTopic(tc.Folder, tc.Topic, func() error {
			result, err := turns.GetTurnResult(l.db.Store, tc.Folder, tc.TurnID)
			if err != nil {
				return err
			}
			if result.Status == "checkpoint" {
				if err := l.stopModelProbe(tc); err != nil {
					return err
				}
				if err := turns.SetRunReturned(l.db.Store, tc.TurnID, ""); err != nil {
					return err
				}
				return l.continueTurn(tc)
			}
			var expected []turns.TurnControlState
			if isProbe {
				expected = append(expected, control)
			}
			recovery, err = q.interrupt(l, tc, expected...)
			if err != nil {
				return err
			}
			if err := turns.SetRunReturned(l.db.Store, tc.TurnID, ""); err != nil {
				return err
			}
			if err := l.stopModelProbe(tc); err != nil {
				return err
			}
			if tc.State == schema.TurnDone {
				return nil
			}
			deferred, err := q.complete(l, tc, runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil,
				turnWork{successor: isProbe && control.Successor})
			if err == nil && !deferred {
				finishTurn(l.db, l.channels, tc.TurnID, endFailed)
			}
			return err
		})
		if err != nil {
			return err
		}
		blocked = blocked || !ok
	}
	if !blocked && recovery.Phase == "probe" {
		return q.rearm(l, recovery)
	}
	due := time.Time{}
	if blocked || control.Phase == "probe" {
		due = q.now().Add(30 * time.Second)
	} else if control.Phase == "open" && q.now().Before(control.NextProbeAt) {
		due = control.NextProbeAt
	} else {
		q.wakeRefused()
	}
	for _, it := range work {
		if due.IsZero() {
			err = l.db.AcknowledgeWork(ctx, it)
		} else {
			err = l.db.RescheduleWork(ctx, it, due)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var ErrDependencyDown = errors.New("execution plane unreachable")

type groupState struct {
	processFailures int
	active          bool
	again           bool
	refused         bool
	candidate       bool
	heldEpisode     string
}

type turnReservation struct {
	folder string
	topic  string
	cron   bool
	turnID string
}

type topicKey struct{ folder, topic string }

func (r turnReservation) key() topicKey { return topicKey{folder: r.folder, topic: r.topic} }

type processMessagesFn func(groupJid string) error

type turnControl struct {
	mu              sync.Mutex
	groups          map[string]*groupState
	activeCount     int
	activeCron      int
	activeTopics    map[topicKey]string
	reservations    map[string]turnReservation
	pending         map[string]turnReservation
	maxConcurrent   int
	waitingGroups   []string
	processMessages processMessagesFn
	shuttingDown    bool
	now             func() time.Time
}

func newTurnControl(maxConcurrent int) *turnControl {
	return &turnControl{
		groups:        make(map[string]*groupState),
		activeTopics:  make(map[topicKey]string),
		reservations:  make(map[string]turnReservation),
		pending:       make(map[string]turnReservation),
		maxConcurrent: maxConcurrent,
		now:           time.Now,
	}
}

func (q *turnControl) getGroup(groupJid string) *groupState {
	s := q.groups[groupJid]
	if s == nil {
		s = &groupState{}
		q.groups[groupJid] = s
	}
	return s
}

func (q *turnControl) SetProcessMessagesFn(fn processMessagesFn) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.processMessages = fn
}

// WithIdleTopic runs fn while admission to an idle (folder, topic) is excluded.
func (q *turnControl) WithIdleTopic(folder, topic string, fn func() error) (bool, error) {
	key := topicKey{folder: folder, topic: topic}
	q.mu.Lock()
	if _, busy := q.activeTopics[key]; busy {
		q.mu.Unlock()
		return false, nil
	}
	q.activeTopics[key] = ""
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		delete(q.activeTopics, key)
		if !q.shuttingDown {
			q.drainWaitingLocked()
		}
		q.mu.Unlock()
	}()
	return true, fn()
}

func (q *turnControl) isTopicHeldByOther(workKey, folder, topic string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	holder, active := q.activeTopics[topicKey{folder: folder, topic: topic}]
	return active && holder != workKey
}

func (q *turnControl) activateLocked(jid string) {
	q.getGroup(jid).active = true
}

func (q *turnControl) canReserve(r turnReservation) bool {
	_, busy := q.activeTopics[r.key()]
	return !busy && q.activeCount < q.maxConcurrent && (!r.cron || q.activeCron == 0)
}

func (q *turnControl) reserveLocked(jid string, r turnReservation) {
	q.reservations[jid] = r
	q.activeCount++
	if r.cron {
		q.activeCron++
	}
	q.activeTopics[r.key()] = jid
}

func (q *turnControl) reserve(jid, folder, topic string, cron bool, turnID string) bool {
	q.mu.Lock()
	r := turnReservation{folder: folder, topic: topic, cron: cron, turnID: turnID}
	prior, reserved := q.reservations[jid]
	if reserved && prior != r {
		q.releaseLocked(jid)
		reserved = false
	}
	if reserved || q.canReserve(r) {
		delete(q.pending, jid)
		q.waitingGroups = slices.DeleteFunc(q.waitingGroups, func(key string) bool { return key == jid })
		if !reserved {
			q.reserveLocked(jid, r)
		}
		q.mu.Unlock()
		return true
	}
	q.pending[jid] = r
	if !slices.Contains(q.waitingGroups, jid) {
		q.waitingGroups = append(q.waitingGroups, jid)
	}
	q.mu.Unlock()
	return false
}

func (q *turnControl) releaseLocked(jid string) {
	r, ok := q.reservations[jid]
	if !ok {
		return
	}
	delete(q.reservations, jid)
	delete(q.activeTopics, r.key())
	q.activeCount--
	if r.cron {
		q.activeCron--
	}
}

func (q *turnControl) release(jid string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.releaseLocked(jid)
	q.drainWaitingLocked()
}

func (q *turnControl) EnqueueMessageCheck(groupJid string) {
	q.mu.Lock()
	if q.shuttingDown {
		q.mu.Unlock()
		return
	}

	s := q.getGroup(groupJid)

	if s.active {
		s.again = true
		q.mu.Unlock()
		return
	}

	q.activateLocked(groupJid)
	q.mu.Unlock()

	go q.runForGroup(groupJid)
}

// Shutdown stops admitting work. A live container is runed's to reap: the
// queue paces dispatch and holds no container handle.
func (q *turnControl) Shutdown() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.shuttingDown = true
	slog.Info("GroupQueue shutting down (containers detached, not killed)",
		"activeCount", q.activeCount)
}

func (q *turnControl) runForGroup(groupJid string) {
	q.mu.Lock()
	fn := q.processMessages
	slog.Debug("starting container for group", "groupJid", groupJid, "activeCount", q.activeCount)
	q.mu.Unlock()

	var err error
	if fn != nil {
		err = fn(groupJid)
	}

	q.mu.Lock()
	s := q.getGroup(groupJid)
	s.active = false
	again := s.again
	s.again = false
	var decision retry.Decision
	if err == nil {
		s.processFailures = 0
	} else {
		now := q.now()
		failure := retry.FromError(err, now)
		decision = retry.Next(s.processFailures, failure, now, time.Time{})
		s.processFailures = decision.Failures
	}
	q.releaseLocked(groupJid)
	shutdown := q.shuttingDown
	if !shutdown {
		q.drainWaitingLocked()
	}
	q.mu.Unlock()
	if err != nil {
		slog.Error("error processing messages for group", "groupJid", groupJid, "err", err)
		if decision.Stop {
			slog.Error(retry.Notice("Message processing failed", decision), "groupJid", groupJid)
		}
	}
	if shutdown {
		return
	}
	if again {
		q.EnqueueMessageCheck(groupJid)
	} else if err != nil && !decision.Stop {
		q.mu.Lock()
		if !q.shuttingDown {
			time.AfterFunc(max(0, decision.NextAt.Sub(q.now())), func() { q.EnqueueMessageCheck(groupJid) })
		}
		q.mu.Unlock()
	}
}

func (q *turnControl) drainWaitingLocked() {
	i := 0
	for !q.shuttingDown && i < len(q.waitingGroups) && q.activeCount < q.maxConcurrent {
		jid := q.waitingGroups[i]
		r := q.pending[jid]
		if q.getGroup(jid).active || !q.canReserve(r) {
			i++
			continue
		}
		q.waitingGroups = append(q.waitingGroups[:i], q.waitingGroups[i+1:]...)
		delete(q.pending, jid)
		q.reserveLocked(jid, r)
		q.activateLocked(jid)
		go q.runForGroup(jid)
	}
}

func (q *turnControl) ActiveCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.activeCount
}
