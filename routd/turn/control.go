package turn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

const DeferredWorkPrefix = "\x00turn:"

var ErrBlocked = errors.New("instance execution paused")

type turnDecision struct {
	retry bool
	trip  bool
	cause string
}

// Work is what admission decided for one turn: the breaker probe it runs as,
// whether it succeeds an earlier probe owner, and the breaker state that held it.
type Work struct {
	Probe     *turns.TurnControlState
	Successor bool
	Held      turns.TurnControlState
}

func (e *Engine) SavePending(tc turns.TurnContext, input, ambient []core.Message) error {
	var err error
	tc.InputKeys, err = MessageKeys(input)
	if err != nil {
		return err
	}
	tc.AmbientKeys, err = MessageKeys(ambient)
	if err != nil {
		return err
	}
	tc.NextAttemptAt = e.now()
	ctx := context.Background()
	prior, exists, err := turns.ReadTurnContext(ctx, e.st, tc.TurnID)
	if err != nil {
		return err
	}
	if exists && prior.State == schema.TurnDone {
		return nil
	}
	cursor := agentCursor(e.st, tc.ChatJID)
	ok, err := turns.SavePendingTurn(ctx, e.st, tc, cursor)
	if err != nil {
		return fmt.Errorf("save pending turn %s: %w", tc.TurnID, err)
	}
	if !ok {
		return e.refusedSave(ctx, tc, cursor)
	}
	return nil
}

// refusedSave names the guard of a refused pending-turn save, as a read made
// after it sees them.
func (e *Engine) refusedSave(ctx context.Context, tc turns.TurnContext, cursor string) error {
	var seen []string
	_, registered, groupErr := groups.GroupByFolderChecked(e.st, tc.Folder)
	now, cursorErr := chats.AgentCursor(e.st, tc.ChatJID)
	stored, exists, err := turns.ReadTurnContext(ctx, e.st, tc.TurnID)
	if err := errors.Join(groupErr, cursorErr, err); err != nil {
		return fmt.Errorf("save pending turn %s refused, and its guards do not read: %w", tc.TurnID, err)
	}
	if !registered {
		seen = append(seen, fmt.Sprintf("group %q is not registered", tc.Folder))
	}
	if exists {
		seen = append(seen, fmt.Sprintf("a turn with this id is stored in state %q", stored.State))
	}
	if now != cursor {
		seen = append(seen, fmt.Sprintf("the agent cursor of chat %s moved from %q to %q", tc.ChatJID, cursor, now))
	}
	if len(seen) == 0 {
		seen = []string{"every guard holds on a later read"}
	}
	return fmt.Errorf("save pending turn %s refused: %s", tc.TurnID, strings.Join(seen, ", "))
}

// Cancel stops the turns of folder that owns accepts: a folder runs several
// topics at once and a stop names one conversation.
func (e *Engine) Cancel(folder string, owns func(turns.TurnContext) bool) ([]string, error) {
	unlock := Lock("\x00checkpoint:" + folder)
	defer unlock()
	var canceled []string
	running, err := turns.RunningTurns(e.st)
	if err != nil {
		return canceled, err
	}
	e.mu.Lock()
	var activeIDs []string
	for _, r := range e.reservations {
		if r.folder == folder {
			activeIDs = append(activeIDs, r.turnID)
		}
	}
	e.mu.Unlock()
	for _, activeID := range activeIDs {
		active, ok := turns.TurnContextOf(e.st, activeID)
		if ok && active.Folder == folder && active.State == schema.TurnDone && !active.RunReturned &&
			!slices.ContainsFunc(running, func(tc turns.TurnContext) bool { return tc.TurnID == activeID }) {
			running = append(running, active)
		}
	}
	for _, tc := range running {
		if tc.Folder != folder || !owns(tc) {
			continue
		}
		for tc.State != schema.TurnDone || !tc.RunReturned {
			before, exists, err := turns.ReadTurnControl(context.Background(), e.st)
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
			ok, err := turns.FinishControlledTurn(context.Background(), e.st, tc, prior, after)
			if err != nil {
				return canceled, err
			}
			current, exists := turns.TurnContextOf(e.st, tc.TurnID)
			if ok || !exists {
				if ok {
					canceled = append(canceled, current.TurnID)
					if err := e.PublishOwedStatus(current); err != nil {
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

func (e *Engine) Admit(tc turns.TurnContext, admission *turns.TurnAdmission, saved *turns.TurnContext) (Work, bool, error) {
	ctx := context.Background()
	prior, priorExists, err := turns.ReadTurnContext(ctx, e.st, tc.TurnID)
	if err != nil {
		return Work{}, false, err
	}
	if priorExists && prior.State == schema.TurnDone {
		return Work{}, false, nil
	}
	before, exists, err := turns.ReadTurnControl(ctx, e.st)
	if err != nil {
		return Work{}, false, err
	}
	admission.Controlled = true
	if exists {
		admission.ControlBefore = &before
	}
	work := Work{}
	if before.Holds(tc.Folder) {
		work.Held = before
		if before.Phase != "open" || e.now().Before(before.NextProbeAt) {
			return work, false, ErrBlocked
		}
		var owner turns.TurnContext
		var ok bool
		if before.ProbeTurnID != "" {
			owner, ok, err = turns.ReadTurnContext(ctx, e.st, before.ProbeTurnID)
			if err != nil {
				return work, false, err
			}
		}
		if ok && owner.State == schema.TurnRunning {
			return work, false, ErrBlocked
		}
		// Under a breaker that holds every folder, the folder of a due probe
		// owner probes first. The folder's own input order, checked before
		// admission, picks the turn.
		ownerIsDue := ok && owner.State == schema.TurnPendingRetry &&
			groupExists(e.st, owner.Folder) && !e.now().Before(owner.NextAttemptAt)
		if before.Folder == "" && ownerIsDue && owner.Folder != tc.Folder {
			return work, false, ErrBlocked
		}
		after := before
		after.Phase, after.ProbeTurnID, after.ProbeAttemptID = "probe", tc.TurnID, admission.AttemptID
		after.Successor = before.Successor || before.ProbeTurnID != tc.TurnID
		admission.ControlAfter = &after
		work.Probe, work.Successor = &after, after.Successor
	}
	var ok bool
	if saved != nil {
		ok, err = turns.ClaimControlledTurn(ctx, e.st, *saved, admission, e.now())
		if err == nil && !ok {
			_, registered, groupErr := groups.GroupByFolderChecked(e.st, tc.Folder)
			current, exists, readErr := turns.ReadTurnContext(ctx, e.st, tc.TurnID)
			switch {
			case groupErr != nil || readErr != nil:
				err = errors.Join(groupErr, readErr)
			case !registered:
				err = fmt.Errorf("claim saved turn %s: %w", tc.TurnID, turns.ErrGroupMissing)
			// A turn another pass, a stop or a retry moved is theirs to run.
			case exists && current.Revision == saved.Revision:
				err = &retry.Error{Failure: retry.Failure{Kind: "transient"}, Err: fmt.Errorf(
					"claim saved turn %s: %w; compare its turn_contexts item, group %q, the cursor of chat %s and turn_control/singleton",
					tc.TurnID, turns.ErrBindingRefused, tc.Folder, tc.ChatJID)}
			}
		}
	} else {
		ok, err = turns.OpenTurnContext(e.st, tc.TurnID, tc.Folder, tc.Topic, tc.ChatJID, tc.Trigger, tc.ReturnTo, admission)
	}
	if errors.Is(err, turns.ErrBindingRefused) {
		// A breaker that moved since this admission read it, and now holds the
		// folder, holds the chat like any breaker.
		now, _, readErr := turns.ReadTurnControl(ctx, e.st)
		if readErr != nil {
			return work, false, readErr
		}
		if now != before && now.Holds(tc.Folder) {
			work.Held = now
			return work, false, ErrBlocked
		}
	}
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

func (e *Engine) Complete(tc turns.TurnContext, out runedv1.RunOutcome, runErr error, work Work) (bool, error) {
	result, err := turns.GetTurnResult(e.st, tc.Folder, tc.TurnID)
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
				sessionID = sessionOf(e.st, tc.Folder, tc.Topic)
			}
			if _, err := turns.RecordTurnResult(e.st, tc.Folder, tc.TurnID, sessionID, "checkpoint", "", turns.TurnUsage{}); err != nil {
				return false, err
			}
		}
		if work.Probe != nil {
			closed := turns.TurnControlState{Phase: "closed", Episode: work.Probe.Episode}
			// A refused close leaves the newer control generation in place.
			if _, err := turns.WriteTurnControl(context.Background(), e.st, work.Probe, closed); err != nil {
				return false, err
			}
		}
		return true, e.ContinueTurn(tc)
	}
	if tc.State == schema.TurnDone && tc.RunReturned && result.Status == "pending" {
		return false, nil
	}
	replied, err := Delivered(e.st, tc)
	if err != nil {
		return false, err
	}
	providerOut := out
	if provider {
		providerOut.Outcome = runedv1.OutcomeError
	}
	decision := classifyTurn(providerOut, runErr, result, replied)
	if work.Probe != nil && runErr == nil && providerOut.Outcome == runedv1.OutcomeOK &&
		result.Status == "pending" && !replied {
		decision = turnDecision{trip: true, cause: "Agent could not complete the request"}
	}
	if provider && decision.trip && !errors.Is(runErr, context.DeadlineExceeded) {
		decision.cause = "Model unavailable"
	}
	failure := retry.FromError(runErr, e.now())
	if provider {
		failure = retry.Failure{Kind: tc.ProviderFailureKind, RetryAt: tc.NextAttemptAt}
	} else {
		if runErr == nil && out.Outcome == runedv1.OutcomeError && !out.Terminal {
			failure.Kind = "transient"
		}
		failure.RetryAt = maxTime(failure.RetryAt, tc.NextAttemptAt)
	}
	retryDecision := retry.Next(tc.RetryCount, failure, e.now(), time.Time{})
	shouldRetry := decision.retry && tc.State == schema.TurnRunning && !retryDecision.Stop
	resetAt := tc.NextAttemptAt
	tc.NextAttemptAt = retryDecision.NextAt
	if work.Successor {
		tc.NextAttemptAt = maxTime(tc.NextAttemptAt, e.now().Add(time.Hour))
	}
	tc.FailureCause = decision.cause
	if out.Busy && runErr == nil && retryDecision.Stop {
		tc.FailureCause = "Execution capacity unavailable"
	}
	for {
		before, exists, err := turns.ReadTurnControl(context.Background(), e.st)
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
				next.NextProbeAt = maxTime(resetAt, e.now().Add(time.Hour))
				if opens && !decision.retry {
					first := retry.Next(0, retry.Failure{Kind: "transient"}, e.now(), time.Time{})
					next.NextProbeAt = maxTime(resetAt, first.NextAt)
				}
				if shouldRetry {
					next.NextProbeAt = tc.NextAttemptAt
					if !work.Successor {
						next.ProbeTurnID = tc.TurnID
					}
				}
			}
			after = &next
		} else if owned && before.Reason == "" {
			after = &turns.TurnControlState{Phase: "closed", Episode: before.Episode}
		} else if owned && work.Probe != nil {
			next := before
			next.Phase, next.ProbeAttemptID = "open", ""
			if out.Busy {
				if shouldRetry {
					next.NextProbeAt = tc.NextAttemptAt
				} else {
					next.ProbeTurnID = ""
					next.NextProbeAt = e.now().Add(time.Hour)
				}
			}
			if before.Episode != work.Probe.Episode {
				next = before
			}
			if before.Episode == work.Probe.Episode && runErr == nil && !decision.trip &&
				out.Outcome == runedv1.OutcomeOK {
				next = turns.TurnControlState{Phase: "closed", Episode: before.Episode}
			}
			after = &next
		}
		var ok bool
		if shouldRetry {
			ok, err = turns.DeferTurn(context.Background(), e.st, turns.DeferredTurn{Turn: tc,
				PriorCursor: agentCursor(e.st, tc.ChatJID), ControlBefore: prior, ControlAfter: after})
		} else if (after != nil || tc.FailureCause != "") && (tc.State == schema.TurnRunning || tc.State == schema.TurnPendingRetry) {
			ok, err = turns.FinishControlledTurn(context.Background(), e.st, tc, prior, after)
		} else if after != nil && provider && decision.trip {
			ok, err = turns.RecordControlledStatus(context.Background(), e.st, tc, prior, *after)
		} else if after != nil {
			ok, err = turns.WriteTurnControl(context.Background(), e.st, prior, *after)
		} else {
			return false, nil
		}
		if err != nil || ok {
			if ok {
				current, _ := turns.TurnContextOf(e.st, tc.TurnID)
				if statusErr := e.PublishOwedStatus(current); err == nil {
					err = statusErr
				}
			}
			return shouldRetry && ok, err
		}
		current, ok := turns.TurnContextOf(e.st, tc.TurnID)
		if !ok || current.State != tc.State || current.AttemptID != tc.AttemptID {
			return false, fmt.Errorf("complete turn %s refused", tc.TurnID)
		}
	}
}

// limitHold reports a breaker that the operator can act on: a spend cap, a
// refused login, or a rate limit that names its reset. A bare 429 is throttling.
func limitHold(state turns.TurnControlState) bool {
	return state.Reason == "spend_limit" || state.Reason == "authentication" ||
		state.Reason == "rate_limit" && state.Folder != ""
}

// Refuse records a provider's refusal of the turn's attempt. started is the
// breaker as written when this refusal begins a limit episode, else nil; the
// episode lasts until a turn succeeds and closes the breaker.
func (e *Engine) Refuse(tc turns.TurnContext, reason string, reset time.Time) (started *turns.TurnControlState, err error) {
	ctx := context.Background()
	now := e.now()
	if !retry.IsProviderReason(reason) {
		reason = "unknown"
	}
	failure := retry.ProviderFailure(reason, reset, now)
	for {
		current, ok, err := turns.ReadTurnContext(ctx, e.st, tc.TurnID)
		if err != nil {
			return nil, err
		}
		if !ok || !groupExists(e.st, tc.Folder) || current.AttemptID != tc.AttemptID || current.RunReturned ||
			current.State != schema.TurnRunning || current.ProviderFailureAttempt == tc.AttemptID {
			return nil, fmt.Errorf("turn attempt is closed")
		}
		before, exists, err := turns.ReadTurnControl(ctx, e.st)
		if err != nil {
			return nil, err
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
		ok, err = turns.RecordControlledProviderFailure(ctx, e.st, current, prior, &after)
		if err != nil {
			return nil, err
		}
		if ok {
			if limitHold(after) && !limitHold(before) {
				return &after, nil
			}
			return nil, nil
		}
	}
}

func maxTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

func (e *Engine) Rearm(probe turns.TurnControlState) error {
	after := probe
	after.Phase, after.ProbeAttemptID = "open", ""
	// A refused rearm leaves the newer control generation pending.
	_, err := turns.WriteTurnControl(context.Background(), e.st, &probe, after)
	return err
}

func (e *Engine) Interrupt(tc turns.TurnContext, expected ...turns.TurnControlState) (turns.TurnControlState, error) {
	before, exists, err := turns.ReadTurnControl(context.Background(), e.st)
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
		after = turns.TurnControlState{Folder: tc.Folder, NextProbeAt: e.now().Add(time.Hour),
			ProbeTurnID: tc.TurnID, ProbeAttemptID: tc.AttemptID}
	}
	after.Phase, after.Episode = "probe", randHex(16)
	ok, err := turns.InterruptTurn(context.Background(), e.st, tc, prior, after)
	if err == nil && !ok {
		err = schema.ErrRefused
	}
	return after, err
}

func (e *Engine) Tick() {
	if err := e.Recover(false); err != nil {
		slog.Error("recover deferred turns", "err", err)
	}
	deferred, err := turns.DeferredTurns(context.Background(), e.st, e.now())
	if err != nil {
		slog.Error("select deferred turns", "err", err)
		return
	}
	for _, tc := range deferred {
		if tc.State != schema.TurnPendingRetry || e.now().Before(tc.NextAttemptAt) {
			continue
		}
		if key := DeferredWorkPrefix + tc.TurnID; !e.waitsForWake(key) {
			e.EnqueueMessageCheck(key)
		}
	}
}

// waitsForWake reports whether a saved turn has a wake of its own: a key queued
// for a reservation drains on release, and a key the breaker holds wakes when
// the probe is due.
func (e *Engine) waitsForWake(key string) bool {
	e.mu.Lock()
	waiting := slices.Contains(e.waitingGroups, key)
	s, ok := e.groups[key]
	var held string
	if ok && s.refused {
		held = s.heldEpisode
	}
	e.mu.Unlock()
	if waiting {
		return true
	}
	if held == "" {
		return false
	}
	control, _, err := turns.ReadTurnControl(context.Background(), e.st)
	return err == nil && control.Episode == held
}

// WakeRefused re-enqueues the work keys a finished turn of folder may have
// unblocked: the refused keys of that folder, and the keys being processed for
// it or for a folder not yet known. An empty folder names them all.
func (e *Engine) WakeRefused(folder string) {
	var refused, processing []string
	e.mu.Lock()
	for jid, s := range e.groups {
		matches := folder == "" || s.folder == folder
		switch {
		case s.refused && matches:
			refused = append(refused, jid)
		case s.candidate && (matches || s.folder == ""):
			processing = append(processing, jid)
		}
	}
	e.mu.Unlock()
	for _, jid := range refused {
		e.Wake(jid)
	}
	// A key still being processed runs again, on its own retry schedule.
	for _, jid := range processing {
		e.EnqueueMessageCheck(jid)
	}
}

func (e *Engine) Recover(startup bool) error {
	ctx := context.Background()
	work, err := e.st.DueWork(ctx, "control", e.now())
	if err != nil || !startup && len(work) == 0 {
		return err
	}
	var live []turns.TurnContext
	if startup {
		live, err = turns.RunningTurns(e.st)
	} else {
		live, err = turns.RecoverableTurns(context.Background(), e.st)
	}
	if err != nil {
		return err
	}
	control, _, err := turns.ReadTurnControl(context.Background(), e.st)
	if err != nil {
		return err
	}
	if control.Phase == "probe" && control.ProbeAttemptID != "" {
		probe, ok, err := turns.ReadTurnContext(ctx, e.st, control.ProbeTurnID)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("interrupted probe has no turn %s", control.ProbeTurnID)
		}
		if !slices.ContainsFunc(live, func(tc turns.TurnContext) bool { return tc.TurnID == probe.TurnID }) {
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
			if err := e.Rearm(control); err != nil {
				return err
			}
			recovery.Phase = "open"
			continue
		}
		ok, err := e.WithIdleTopic(tc.Folder, tc.Topic, func() error {
			result, err := turns.GetTurnResult(e.st, tc.Folder, tc.TurnID)
			if err != nil {
				return err
			}
			if result.Status == "checkpoint" {
				if err := e.host.StopModelProbe(tc); err != nil {
					return err
				}
				if err := turns.SetRunReturned(e.st, tc.TurnID, ""); err != nil {
					return err
				}
				return e.ContinueTurn(tc)
			}
			var expected []turns.TurnControlState
			if isProbe {
				expected = append(expected, control)
			}
			recovery, err = e.Interrupt(tc, expected...)
			if err != nil {
				return err
			}
			if err := turns.SetRunReturned(e.st, tc.TurnID, ""); err != nil {
				return err
			}
			if err := e.host.StopModelProbe(tc); err != nil {
				return err
			}
			if tc.State == schema.TurnDone {
				return nil
			}
			deferred, err := e.Complete(tc, runedv1.RunOutcome{Outcome: runedv1.OutcomeError}, nil,
				Work{Successor: isProbe && control.Successor})
			if err == nil && !deferred {
				e.FinishTurn(e.host.Channels(), tc.TurnID, EndFailed)
			}
			return err
		})
		if err != nil {
			return err
		}
		blocked = blocked || !ok
	}
	if !blocked && recovery.Phase == "probe" {
		return e.Rearm(recovery)
	}
	due := time.Time{}
	if blocked || control.Phase == "probe" {
		due = e.now().Add(30 * time.Second)
	} else if control.Phase == "open" && e.now().Before(control.NextProbeAt) {
		due = control.NextProbeAt
	} else {
		e.WakeRefused("")
	}
	for _, it := range work {
		if due.IsZero() {
			err = e.st.AcknowledgeWork(ctx, it)
		} else {
			err = e.st.RescheduleWork(ctx, it, due)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var ErrDependencyDown = errors.New("execution plane unreachable")

type groupState struct {
	// decision is the retry state of the key's last pass: zero after a success.
	decision    retry.Decision
	active      bool
	again       bool
	woken       bool
	refused     bool
	folder      string
	candidate   bool
	heldEpisode string
}

type turnReservation struct {
	folder string
	topic  string
	cron   bool
	turnID string
}

type topicKey struct{ folder, topic string }

func (r turnReservation) key() topicKey { return topicKey{folder: r.folder, topic: r.topic} }

func (e *Engine) getGroup(groupJid string) *groupState {
	s := e.groups[groupJid]
	if s == nil {
		s = &groupState{}
		e.groups[groupJid] = s
	}
	return s
}

// WithIdleTopic runs fn while admission to an idle (folder, topic) is excluded.
func (e *Engine) WithIdleTopic(folder, topic string, fn func() error) (bool, error) {
	key := topicKey{folder: folder, topic: topic}
	e.mu.Lock()
	if _, busy := e.activeTopics[key]; busy {
		e.mu.Unlock()
		return false, nil
	}
	e.activeTopics[key] = ""
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.activeTopics, key)
		if !e.shuttingDown {
			e.drainWaitingLocked()
		}
		e.mu.Unlock()
	}()
	return true, fn()
}

func (e *Engine) TopicHeldByOther(workKey, folder, topic string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	holder, active := e.activeTopics[topicKey{folder: folder, topic: topic}]
	return active && holder != workKey
}

func (e *Engine) activateLocked(jid string) {
	s := e.getGroup(jid)
	s.active = true
	// The pass answers the retry that was due, so its timer has nothing left to do.
	s.decision.NextAt = time.Time{}
}

func (e *Engine) canReserve(r turnReservation) bool {
	_, busy := e.activeTopics[r.key()]
	return !busy && e.activeCount < e.maxConcurrent && (!r.cron || e.activeCron == 0)
}

// ActiveTopicsOf returns the other running topics of folder, sorted; the root
// topic is "main".
func (e *Engine) ActiveTopicsOf(folder, excludeTopic string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var topics []string
	for _, r := range e.reservations {
		if r.folder != folder || r.topic == excludeTopic {
			continue
		}
		name := r.topic
		if name == "" {
			name = "main"
		}
		topics = append(topics, name)
	}
	slices.Sort(topics)
	return slices.Compact(topics)
}

func (e *Engine) reserveLocked(jid string, r turnReservation) {
	e.reservations[jid] = r
	e.activeCount++
	if r.cron {
		e.activeCron++
	}
	e.activeTopics[r.key()] = jid
}

func (e *Engine) Reserve(jid, folder, topic string, cron bool, turnID string) bool {
	e.mu.Lock()
	r := turnReservation{folder: folder, topic: topic, cron: cron, turnID: turnID}
	prior, reserved := e.reservations[jid]
	if reserved && prior != r {
		e.releaseLocked(jid)
		reserved = false
	}
	if reserved || e.canReserve(r) {
		delete(e.pending, jid)
		e.waitingGroups = slices.DeleteFunc(e.waitingGroups, func(key string) bool { return key == jid })
		if !reserved {
			e.reserveLocked(jid, r)
		}
		e.mu.Unlock()
		return true
	}
	e.pending[jid] = r
	if !slices.Contains(e.waitingGroups, jid) {
		e.waitingGroups = append(e.waitingGroups, jid)
	}
	e.mu.Unlock()
	return false
}

func (e *Engine) releaseLocked(jid string) {
	r, ok := e.reservations[jid]
	if !ok {
		return
	}
	delete(e.reservations, jid)
	delete(e.activeTopics, r.key())
	e.activeCount--
	if r.cron {
		e.activeCron--
	}
}

func (e *Engine) Release(jid string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.releaseLocked(jid)
	e.drainWaitingLocked()
}

// EnqueueMessageCheck runs the work key unless its last failure says not yet,
// or never: a maintenance check.
func (e *Engine) EnqueueMessageCheck(groupJid string) { e.enqueue(groupJid, false) }

// Wake runs the work key whatever its last failure says: new input or a control
// event can change the outcome.
func (e *Engine) Wake(groupJid string) { e.enqueue(groupJid, true) }

func (e *Engine) enqueue(groupJid string, wake bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.enqueueLocked(groupJid, wake)
}

func (e *Engine) enqueueLocked(groupJid string, wake bool) {
	if e.shuttingDown {
		return
	}

	s := e.getGroup(groupJid)
	if wake {
		s.decision.NextAt, s.decision.Stop = time.Time{}, false
	}

	if s.active {
		s.again = true
		s.woken = s.woken || wake
		return
	}

	if !s.decision.IsDue(e.now()) {
		return
	}

	e.activateLocked(groupJid)
	go e.runForGroup(groupJid)
}

// Shutdown stops admitting work. A live container is runed's to reap: the
// queue paces dispatch and holds no container handle.
func (e *Engine) Shutdown() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.shuttingDown = true
	slog.Info("GroupQueue shutting down (containers detached, not killed)",
		"activeCount", e.activeCount)
}

func (e *Engine) runForGroup(groupJid string) {
	e.mu.Lock()
	host := e.host
	slog.Debug("starting container for group", "groupJid", groupJid, "activeCount", e.activeCount)
	e.mu.Unlock()

	var err error
	if host != nil {
		err = host.ProcessMessages(groupJid)
	}

	e.mu.Lock()
	s := e.getGroup(groupJid)
	s.active = false
	again, woken := s.again, s.woken
	s.again, s.woken = false, false
	s.decision.Record(err, e.now(), time.Time{})
	decision := s.decision
	e.releaseLocked(groupJid)
	if err == nil && !again && !s.refused && strings.HasPrefix(groupJid, DeferredWorkPrefix) {
		delete(e.groups, groupJid)
	}
	shutdown := e.shuttingDown
	if !shutdown {
		e.drainWaitingLocked()
	}
	e.mu.Unlock()
	if err != nil {
		slog.Error("error processing messages for group", "groupJid", groupJid, "err", err)
		if decision.Stop {
			slog.Error(retry.Notice("Message processing failed", decision), "groupJid", groupJid)
		}
	}
	if shutdown {
		return
	}
	if err != nil && !decision.Stop {
		e.mu.Lock()
		if !e.shuttingDown {
			time.AfterFunc(max(0, decision.NextAt.Sub(e.now())), func() { e.retryDue(groupJid, decision.NextAt) })
		}
		e.mu.Unlock()
	}
	switch {
	case woken:
		e.Wake(groupJid)
	case again:
		e.EnqueueMessageCheck(groupJid)
	}
}

// ForgetFailure drops the retry state of a work key, so the next check runs it:
// the operator asked for a retry.
func (e *Engine) ForgetFailure(groupJid string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.groups[groupJid]
	if !ok {
		return
	}
	s.decision = retry.Decision{}
	if s.active {
		// The pass in progress records its own failure when it ends.
		s.again, s.woken = true, true
	}
}

// retryDue is a retry timer's wake; a wake or a later pass since it was set
// makes it obsolete.
func (e *Engine) retryDue(groupJid string, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.groups[groupJid]; ok && s.decision.NextAt.Equal(at) {
		e.enqueueLocked(groupJid, true)
	}
}

func (e *Engine) drainWaitingLocked() {
	i := 0
	for !e.shuttingDown && i < len(e.waitingGroups) && e.activeCount < e.maxConcurrent {
		jid := e.waitingGroups[i]
		r := e.pending[jid]
		if e.getGroup(jid).active || !e.canReserve(r) {
			i++
			continue
		}
		e.waitingGroups = append(e.waitingGroups[:i], e.waitingGroups[i+1:]...)
		delete(e.pending, jid)
		e.reserveLocked(jid, r)
		e.activateLocked(jid)
		go e.runForGroup(jid)
	}
}

func (e *Engine) ActiveCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.activeCount
}
