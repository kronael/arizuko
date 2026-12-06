package turns

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/tasks"
)

type TurnControlState struct {
	Phase   string
	Episode string
	// Folder is the one folder an open breaker holds. Empty holds every folder.
	Folder string
	// Reason is the provider's reason when a provider refusal opened the breaker.
	Reason         string
	NextProbeAt    time.Time
	ProbeTurnID    string
	ProbeAttemptID string
	Successor      bool
}

func (c TurnControlState) Holds(folder string) bool {
	return c.Phase != "" && c.Phase != "closed" && (c.Folder == "" || c.Folder == folder)
}

type TurnAdmission struct {
	AttemptID   string
	InputLast   string
	InputKeys   []objstore.Key
	AmbientKeys []objstore.Key
	// Addressed and TriggerMsgID are the turn's own facts, written with the
	// admission. An empty TriggerMsgID keeps the stored one.
	Addressed     bool
	TriggerMsgID  string
	Controlled    bool
	ControlBefore *TurnControlState
	ControlAfter  *TurnControlState
}

func controlAdmission(before, after *TurnControlState) ([]objstore.Check, []objstore.Write) {
	if after != nil {
		return nil, []objstore.Write{controlWrite(before, *after)}
	}
	cond := controlWrite(before, TurnControlState{}).Cond
	return []objstore.Check{{Entity: store.TurnControl, Key: turnControlKey(), Cond: cond}}, nil
}

func turnControlKey() objstore.Key {
	return objstore.Key{Partition: store.OwnerRoutd, Sort: "singleton"}
}

func ReadTurnControl(ctx context.Context, s *store.Store) (TurnControlState, bool, error) {
	it, ok, err := s.ItemAt(ctx, store.TurnControl, turnControlKey())
	if err != nil || !ok {
		return TurnControlState{}, ok, err
	}
	at, err := time.Parse(time.RFC3339Nano, it.Attrs["next_probe_at"])
	if it.Attrs["next_probe_at"] != "" && err != nil {
		return TurnControlState{}, false, err
	}
	return TurnControlState{Phase: it.Attrs["phase"], Episode: it.Attrs["episode"],
		Folder: it.Attrs["folder"], Reason: it.Attrs["reason"], NextProbeAt: at,
		ProbeTurnID: it.Attrs["probe_turn_id"], ProbeAttemptID: it.Attrs["probe_attempt_id"],
		Successor: it.Attrs["successor"] == store.FlagSet}, true, nil
}

func controlAttrs(state TurnControlState) map[string]string {
	attrs := map[string]string{"phase": state.Phase, "episode": state.Episode}
	if !state.NextProbeAt.IsZero() {
		attrs["next_probe_at"] = core.TS(state.NextProbeAt)
	}
	store.SetAttr(attrs, "folder", state.Folder)
	store.SetAttr(attrs, "reason", state.Reason)
	store.SetAttr(attrs, "probe_turn_id", state.ProbeTurnID)
	store.SetAttr(attrs, "probe_attempt_id", state.ProbeAttemptID)
	if state.Successor {
		attrs["successor"] = store.FlagSet
	}
	return attrs
}

func controlWrite(before *TurnControlState, after TurnControlState) objstore.Write {
	attrs := controlAttrs(after)
	write := objstore.Write{Op: objstore.Put, Entity: store.TurnControl, Key: turnControlKey(), Attrs: attrs, Cond: objstore.Cond{Item: objstore.ItemAbsent}}
	if before != nil {
		write.Op = objstore.Update
		write.Cond = objstore.Cond{}
		old := controlAttrs(*before)
		for _, name := range []string{"phase", "episode", "folder", "reason", "next_probe_at", "probe_turn_id", "probe_attempt_id", "successor"} {
			cmp := objstore.Cmp{Attr: name, Op: objstore.Eq, Value: old[name]}
			if _, ok := old[name]; !ok {
				cmp.Op = objstore.Absent
			}
			write.Cond.Where = append(write.Cond.Where, cmp)
		}
		write.Remove = store.MissingAttrs(attrs, "folder", "reason", "next_probe_at", "probe_turn_id", "probe_attempt_id", "successor")
	}
	return write
}

func WriteTurnControl(ctx context.Context, s *store.Store, before *TurnControlState, after TurnControlState) (bool, error) {
	return s.TryWriteEntities(ctx, nil, controlWrite(before, after))
}

// InterruptTurn fences recovery against the observed turn lifecycle and control.
func InterruptTurn(ctx context.Context, s *store.Store, tc TurnContext, before *TurnControlState, after TurnControlState) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	entity, it, exists, err := findTurn(ctx, s, key)
	if err != nil || !exists {
		return false, err
	}
	current, err := turnFrom(it)
	if err != nil {
		return false, err
	}
	if current.State != tc.State || current.AttemptID != tc.AttemptID || current.RunReturned != tc.RunReturned || current.Folder != tc.Folder {
		return false, nil
	}
	checks := []objstore.Check{{Entity: entity, Key: key, Cond: objstore.Cond{Item: objstore.ItemPresent,
		Where: []objstore.Cmp{tasks.AttrIs(objstore.IndexRevision, it.Attrs[objstore.IndexRevision])}}}}
	return s.TryWriteEntities(ctx, checks, controlWrite(before, after))
}

type DeferredTurn struct {
	Turn          TurnContext
	PriorCursor   string
	ControlBefore *TurnControlState
	ControlAfter  *TurnControlState
}

func SavePendingTurn(ctx context.Context, s *store.Store, tc TurnContext, priorCursor string) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	group, err := groups.GroupKey(tc.Folder)
	if err != nil {
		return false, err
	}
	chat, err := chats.ChatKey(tc.ChatJID)
	if err != nil {
		return false, err
	}
	if tc.InputLast == "" || tc.NextAttemptAt.IsZero() || len(tc.InputKeys) == 0 {
		return false, fmt.Errorf("save pending turn %s: missing input or due time", tc.TurnID)
	}
	input, err := json.Marshal(tc.InputKeys)
	if err != nil {
		return false, err
	}
	ambient, err := json.Marshal(tc.AmbientKeys)
	if err != nil {
		return false, err
	}
	attrs := map[string]string{
		store.AttrTurnState: store.TurnPendingRetry, "attempt_id": rand.Text(),
		store.AttrTurnFolder: tc.Folder, attrTurnChatJID: tc.ChatJID,
		"input_last": tc.InputLast, "input_keys": string(input),
		"ambient_keys": string(ambient), "next_attempt_at": core.TS(tc.NextAttemptAt),
		store.AttrTurnStartedAt: core.TS(tc.NextAttemptAt),
	}
	store.SetAttr(attrs, attrTurnTopic, tc.Topic)
	store.SetAttr(attrs, attrTurnTrigger, tc.Trigger)
	store.SetAttr(attrs, attrTurnTriggerMsg, tc.TriggerMsgID)
	store.SetAttr(attrs, "session_id", tc.SessionID)
	store.SetAttr(attrs, attrTurnReturnTo, tc.ReturnTo)
	if tc.Addressed {
		attrs[attrTurnAddressed] = store.FlagSet
	}
	cursor := objstore.Cmp{Attr: store.AttrChatAgentCursor, Op: objstore.Eq, Value: priorCursor}
	if priorCursor == "" {
		cursor.Op = objstore.Absent
	}
	return s.TryWriteEntities(ctx, []objstore.Check{{Entity: store.Groups, Key: group, Cond: objstore.Cond{Item: objstore.ItemPresent}}},
		objstore.Write{Op: objstore.Put, Entity: store.TurnContexts, Key: key, Attrs: attrs, Cond: objstore.Cond{Item: objstore.ItemAbsent}},
		objstore.Write{Op: objstore.Update, Entity: store.Chats, Key: chat, Attrs: map[string]string{store.AttrChatAgentCursor: max(priorCursor, tc.InputLast)}, Cond: objstore.Cond{Where: []objstore.Cmp{cursor}}})
}

func RecordControlledProviderFailure(ctx context.Context, s *store.Store, tc TurnContext, controlBefore, controlAfter *TurnControlState) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	group, err := groups.GroupKey(tc.Folder)
	if err != nil {
		return false, err
	}
	if (tc.ProviderFailureKind != "transient" && tc.ProviderFailureKind != "permanent") || tc.AttemptID == "" || tc.ProviderFailureAttempt == tc.AttemptID || controlAfter == nil {
		return false, fmt.Errorf("record provider failure %s: invalid binding", tc.TurnID)
	}
	marker := objstore.Cmp{Attr: "provider_failure_attempt", Op: objstore.Eq, Value: tc.ProviderFailureAttempt}
	if tc.ProviderFailureAttempt == "" {
		marker.Op = objstore.Absent
	}
	attrs := map[string]string{"provider_failure_attempt": tc.AttemptID, "provider_failure_kind": tc.ProviderFailureKind, "status_owed": "waiting", "failure_cause": tc.FailureCause}
	var remove []string
	if tc.NextAttemptAt.IsZero() {
		remove = []string{"next_attempt_at"}
	} else {
		attrs["next_attempt_at"] = core.TS(tc.NextAttemptAt)
	}
	return s.TryWriteEntities(ctx, []objstore.Check{{Entity: store.Groups, Key: group, Cond: objstore.Cond{Item: objstore.ItemPresent}}},
		controlWrite(controlBefore, *controlAfter), objstore.Write{
			Op: objstore.Update, Entity: store.TurnContexts, Key: key,
			Attrs: attrs, Remove: remove,
			Cond: objstore.Cond{Where: []objstore.Cmp{
				{Attr: store.AttrTurnState, Op: objstore.Eq, Value: store.TurnRunning},
				{Attr: store.AttrTurnRunReturned, Op: objstore.Absent},
				{Attr: store.AttrTurnFolder, Op: objstore.Eq, Value: tc.Folder},
				{Attr: "attempt_id", Op: objstore.Eq, Value: tc.AttemptID}, marker,
			}},
		})
}

func FinishControlledTurn(ctx context.Context, s *store.Store, tc TurnContext, before, after *TurnControlState) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	group, err := groups.GroupKey(tc.Folder)
	if err != nil {
		return false, err
	}
	if tc.AttemptID == "" || (!store.IsActiveTurnState(tc.State) && tc.State != store.TurnDone) {
		return false, fmt.Errorf("finish turn %s: invalid binding", tc.TurnID)
	}
	checks, writes := controlAdmission(before, after)
	checks = append(checks, objstore.Check{Entity: store.Groups, Key: group, Cond: objstore.Cond{Item: objstore.ItemPresent}})
	attrs := map[string]string{store.AttrTurnState: store.TurnDone, store.AttrTurnRunReturned: store.FlagSet}
	if tc.FailureCause != "" {
		attrs["failure_cause"] = tc.FailureCause
		attrs["status_owed"] = "final"
	}
	if tc.StatusOwed == "stopped" {
		attrs["status_owed"] = "stopped"
	}
	write := objstore.Write{Op: objstore.Update, Entity: store.TurnContexts, Key: key,
		Attrs:  attrs,
		Remove: []string{"next_attempt_at"}, Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: store.AttrTurnState, Op: objstore.Eq, Value: tc.State},
			{Attr: store.AttrTurnFolder, Op: objstore.Eq, Value: tc.Folder},
			{Attr: "attempt_id", Op: objstore.Eq, Value: tc.AttemptID},
		}}}
	if tc.State == store.TurnDone {
		write.Cond.Where = append(write.Cond.Where, objstore.Cmp{Attr: store.AttrTurnRunReturned, Op: objstore.Absent})
	}
	return writeTurn(ctx, s, checks, writes, write)
}

func DeferredTurns(ctx context.Context, s *store.Store, now time.Time) ([]TurnContext, error) {
	turns, err := liveTurns(ctx, s, func(tc TurnContext) bool {
		return tc.State == store.TurnPendingRetry && !tc.NextAttemptAt.IsZero() && !tc.NextAttemptAt.After(now)
	})
	slices.SortStableFunc(turns, func(a, b TurnContext) int { return a.NextAttemptAt.Compare(b.NextAttemptAt) })
	return turns, err
}

func DeferredMessages(ctx context.Context, s *store.Store, keys []objstore.Key) ([]core.Message, error) {
	msgs := make([]core.Message, 0, len(keys))
	for _, key := range keys {
		item, ok, err := s.ItemAt(ctx, store.Messages, key)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("deferred message %q/%q is missing", key.Partition, key.Sort)
		}
		msgs = append(msgs, messages.MessageFrom(item))
	}
	return msgs, nil
}

func DeferTurn(ctx context.Context, s *store.Store, d DeferredTurn) (bool, error) {
	tc := d.Turn
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	group, err := groups.GroupKey(tc.Folder)
	if err != nil {
		return false, err
	}
	chat, err := chats.ChatKey(tc.ChatJID)
	if err != nil {
		return false, err
	}
	if tc.AttemptID == "" || tc.InputLast == "" || tc.NextAttemptAt.IsZero() {
		return false, fmt.Errorf("defer turn %s: missing attempt, cursor or due time", tc.TurnID)
	}
	input, err := json.Marshal(tc.InputKeys)
	if err != nil {
		return false, err
	}
	ambient, err := json.Marshal(tc.AmbientKeys)
	if err != nil {
		return false, err
	}
	cursor := objstore.Cmp{Attr: store.AttrChatAgentCursor, Op: objstore.Eq, Value: d.PriorCursor}
	if d.PriorCursor == "" {
		cursor.Op = objstore.Absent
	}
	count := objstore.Cmp{Attr: attrTurnRetryCount, Op: objstore.Eq, Value: strconv.Itoa(tc.RetryCount)}
	if tc.RetryCount == 0 {
		count.Op = objstore.Absent
	}
	writes := []objstore.Write{
		{Op: objstore.Update, Entity: store.TurnContexts, Key: key, Attrs: map[string]string{
			store.AttrTurnState: store.TurnPendingRetry, attrTurnRetryCount: strconv.Itoa(tc.RetryCount + 1),
			"input_keys": string(input), "ambient_keys": string(ambient), "input_last": tc.InputLast,
			"next_attempt_at": core.TS(tc.NextAttemptAt), "failure_cause": tc.FailureCause,
		}, Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: store.AttrTurnState, Op: objstore.Eq, Value: store.TurnRunning},
			{Attr: "attempt_id", Op: objstore.Eq, Value: tc.AttemptID},
			{Attr: store.AttrTurnFolder, Op: objstore.Eq, Value: tc.Folder},
			{Attr: attrTurnChatJID, Op: objstore.Eq, Value: tc.ChatJID},
			count,
		}}},
		{Op: objstore.Update, Entity: store.Chats, Key: chat, Attrs: map[string]string{store.AttrChatAgentCursor: max(d.PriorCursor, tc.InputLast)}, Cond: objstore.Cond{Where: []objstore.Cmp{cursor}}},
	}
	if tc.FailureCause != "" {
		writes[0].Attrs["status_owed"] = "waiting"
	} else {
		writes[0].Remove = []string{"status_owed"}
	}
	if d.ControlAfter != nil {
		writes = append(writes, controlWrite(d.ControlBefore, *d.ControlAfter))
	}
	return s.TryWriteEntities(ctx, []objstore.Check{{Entity: store.Groups, Key: group, Cond: objstore.Cond{Item: objstore.ItemPresent}}}, writes...)
}

func ClaimDeferredTurn(ctx context.Context, s *store.Store, tc TurnContext, attemptID string, now time.Time) (bool, error) {
	return claimDeferredTurn(ctx, s, tc, &TurnAdmission{AttemptID: attemptID}, now, nil, nil)
}

func RequeueDeferredTurn(ctx context.Context, s *store.Store, tc TurnContext, due time.Time) (bool, error) {
	return requeueTurn(ctx, s, tc, due, nil)
}

// RetryNow makes the breaker, tc, or both due at now in one guarded batch. A
// nil control leaves the breaker as it is; a nil tc requeues no turn.
func RetryNow(ctx context.Context, s *store.Store, control *TurnControlState, tc *TurnContext, now time.Time) (bool, error) {
	var writes []objstore.Write
	if control != nil {
		due := *control
		due.NextProbeAt = now
		writes = append(writes, controlWrite(control, due))
	}
	if tc == nil {
		return s.TryWriteEntities(ctx, nil, writes...)
	}
	return requeueTurn(ctx, s, *tc, now, writes)
}

func requeueTurn(ctx context.Context, s *store.Store, tc TurnContext, due time.Time, others []objstore.Write) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	group, err := groups.GroupKey(tc.Folder)
	if err != nil {
		return false, err
	}
	where := []objstore.Cmp{
		tasks.AttrIs(objstore.IndexRevision, tc.Revision),
		tasks.AttrIs("attempt_id", tc.AttemptID),
		tasks.AttrIs(store.AttrTurnFolder, tc.Folder),
	}
	if tc.State == store.TurnPendingRetry {
		where = append(where, tasks.AttrIs("next_attempt_at", core.TS(tc.NextAttemptAt)))
	}
	return s.TryWriteEntities(ctx, []objstore.Check{{Entity: store.Groups, Key: group,
		Cond: objstore.Cond{Item: objstore.ItemPresent}}}, append(others, objstore.Write{
		Op: objstore.Update, Entity: store.TurnContexts, Key: key,
		Attrs: map[string]string{store.AttrTurnState: store.TurnPendingRetry, "next_attempt_at": core.TS(due)},
		Cond:  objstore.Cond{Where: where},
	})...)
}

func ClaimControlledTurn(ctx context.Context, s *store.Store, tc TurnContext,
	admission *TurnAdmission, now time.Time) (bool, error) {
	if admission == nil {
		return false, fmt.Errorf("claim turn %s: missing admission", tc.TurnID)
	}
	checks, writes := controlAdmission(admission.ControlBefore, admission.ControlAfter)
	return claimDeferredTurn(ctx, s, tc, admission, now, checks, writes)
}

func claimDeferredTurn(ctx context.Context, s *store.Store, tc TurnContext,
	admission *TurnAdmission, now time.Time, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	if admission == nil || admission.AttemptID == "" || tc.AttemptID == "" || tc.State != store.TurnPendingRetry {
		return false, fmt.Errorf("claim turn %s: invalid binding", tc.TurnID)
	}
	group, err := groups.GroupKey(tc.Folder)
	if err != nil {
		return false, err
	}
	checks = append(checks, objstore.Check{Entity: store.Groups, Key: group, Cond: objstore.Cond{Item: objstore.ItemPresent}})
	if tc.InputLast != "" {
		chat, err := chats.ChatKey(tc.ChatJID)
		if err != nil {
			return false, err
		}
		item, exists, err := s.ItemAt(ctx, store.Chats, chat)
		if err != nil {
			return false, err
		}
		if !exists {
			writes = append(writes, objstore.Write{Op: objstore.Put, Entity: store.Chats, Key: chat,
				Attrs: map[string]string{store.AttrChatAgentCursor: tc.InputLast}, Cond: objstore.Cond{Item: objstore.ItemAbsent}})
		} else if cursor, present := item.Attrs[store.AttrChatAgentCursor]; cursor < tc.InputLast {
			cmp := objstore.Cmp{Attr: store.AttrChatAgentCursor, Op: objstore.Lt, Value: tc.InputLast}
			if !present {
				cmp.Op = objstore.Absent
			}
			writes = append(writes, objstore.Write{Op: objstore.Update, Entity: store.Chats, Key: chat,
				Attrs: map[string]string{store.AttrChatAgentCursor: tc.InputLast}, Cond: objstore.Cond{Where: []objstore.Cmp{cmp}}})
		}
	}
	update := objstore.Write{Op: objstore.Update, Entity: store.TurnContexts, Key: key,
		Attrs:  map[string]string{store.AttrTurnState: store.TurnRunning, "attempt_id": admission.AttemptID, store.AttrTurnStartedAt: core.TS(now)},
		Remove: []string{store.AttrTurnRunReturned, attrTurnRunID, "next_attempt_at"},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			tasks.AttrIs(objstore.IndexRevision, tc.Revision),
			{Attr: store.AttrTurnFolder, Op: objstore.Eq, Value: tc.Folder},
			{Attr: "attempt_id", Op: objstore.Eq, Value: tc.AttemptID},
			tasks.AttrIs("next_attempt_at", core.TS(tc.NextAttemptAt)),
			{Attr: "next_attempt_at", Op: objstore.Le, Value: core.TS(now)},
		}}}
	if tc.RetryCount > 0 && tc.FailureCause != "" {
		update.Attrs["status_owed"] = "running"
	}
	return s.TryWriteEntities(ctx, checks, append(writes, update)...)
}

// OwedTurnStatuses includes completed turns whose lifecycle status still needs publication.
func OwedTurnStatuses(ctx context.Context, s *store.Store) ([]TurnContext, error) {
	return liveTurns(ctx, s, func(tc TurnContext) bool { return tc.StatusOwed != "" })
}

func AcknowledgeTurnStatus(ctx context.Context, s *store.Store, tc TurnContext) error {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return err
	}
	count := objstore.Cmp{Attr: attrTurnRetryCount, Op: objstore.Eq, Value: strconv.Itoa(tc.RetryCount)}
	if tc.RetryCount == 0 {
		count.Op = objstore.Absent
	}
	attempt := objstore.Cmp{Attr: "attempt_id", Op: objstore.Eq, Value: tc.AttemptID}
	if tc.AttemptID == "" {
		attempt.Op = objstore.Absent
	}

	_, err = writeTurn(ctx, s, nil, nil, objstore.Write{Op: objstore.Update, Entity: store.TurnContexts, Key: key, Remove: []string{"status_owed"}, Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{attempt, {Attr: "status_owed", Op: objstore.Eq, Value: tc.StatusOwed}, {Attr: store.AttrTurnState, Op: objstore.Eq, Value: tc.State}, count}}})
	return err
}

func RecordControlledStatus(ctx context.Context, s *store.Store, tc TurnContext, before *TurnControlState, after TurnControlState) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	group, err := groups.GroupKey(tc.Folder)
	if err != nil {
		return false, err
	}
	return writeTurn(ctx, s, []objstore.Check{{Entity: store.Groups, Key: group, Cond: objstore.Cond{Item: objstore.ItemPresent}}}, []objstore.Write{controlWrite(before, after)}, objstore.Write{Op: objstore.Update, Entity: store.TurnContexts, Key: key, Attrs: map[string]string{"status_owed": "final", "failure_cause": tc.FailureCause}, Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{{Attr: "attempt_id", Op: objstore.Eq, Value: tc.AttemptID}, {Attr: store.AttrTurnState, Op: objstore.Eq, Value: tc.State}}}})
}

func FinishTurnStatus(ctx context.Context, s *store.Store, tc TurnContext) (bool, error) {
	key, err := store.TurnKey(tc.TurnID)
	if err != nil {
		return false, err
	}
	phase := "cleared"
	if tc.StatusOwed == "final" || tc.StatusOwed == "stopped" {
		phase = tc.StatusOwed
	}
	owed := objstore.Cmp{Attr: "status_owed", Op: objstore.Eq, Value: tc.StatusOwed}
	if tc.StatusOwed == "" {
		owed.Op = objstore.Absent
	}
	attempt := objstore.Cmp{Attr: "attempt_id", Op: objstore.Eq, Value: tc.AttemptID}
	if tc.AttemptID == "" {
		attempt.Op = objstore.Absent
	}
	return writeTurn(ctx, s, nil, nil, objstore.Write{Op: objstore.Update, Entity: store.TurnContexts, Key: key, Attrs: map[string]string{store.AttrTurnState: store.TurnDone, "status_owed": phase}, Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{{Attr: store.AttrTurnState, Op: objstore.Eq, Value: tc.State}, attempt, owed}}})
}
