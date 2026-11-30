package store

// turn_context.go holds every read and write of `turn_context`: one item per
// live turn, carrying where the turn came from, where its answer goes, what
// state it is in, and the hash of the gateway key that metered it. A finished
// turn moves to `turn_archive` (turn_archive.go).
//
// The partition is OwnerRoutd and the sort key the turn id: a late frame
// arrives carrying a turn id and nothing else. Crash recovery, the deferred
// and owed-status passes and the expiry sweep read the one partition, which
// holds only the live turns.
//
// started_at is ordered: the expiry sweep compares it with
// `<`, and the live rows carried FOUR widths, so a stale turn survived its own
// sweep (BUGS L97). gateway_key_hash IS A POINTER AND THE ONLY ONE: arizuko
// stores WHICH key metered a turn and never the number; `GET /v1/cost?turn_id=`
// resolves it at the gateway (routd/README.md), and anteval reads that endpoint as
// its settle barrier.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
)

// The attributes a turn item carries. `turn_id` is the coordinate.
const (
	attrTurnFolder      = "folder"
	attrTurnTopic       = "topic"
	attrTurnChatJID     = "chat_jid"
	attrTurnTrigger     = "trigger_sender"
	attrTurnTriggerMsg  = "trigger_msg_id"
	attrTurnReturnTo    = "return_to"
	attrTurnRunID       = "run_id"
	attrTurnState       = "state"
	attrTurnRunReturned = "run_returned"
	attrTurnRetryCount  = "retry_count"
	attrTurnGatewayKey  = "gateway_key_hash"
	attrTurnAddressed   = "addressed"
	attrTurnNudged      = "nudged"
	// AttrTurnStartedAt is when the turn was dispatched, the only attribute
	// used by the expiry sweep. Exported because the move that carries these
	// rows names the instant it re-renders.
	AttrTurnStartedAt = "started_at"
)

var ErrGroupMissing = errors.New("group is missing")

var ErrTurnDeferred = errors.New("turn is deferred")

func IsActiveTurnState(state string) bool {
	return state == TurnRunning || state == TurnPendingRetry
}

// The lifecycle states a turn passes through. `done` and `expired` are the two
// terminal ones, and they are DISTINCT: expiring a stale turn must not trip the
// done-guard against a legitimate re-dispatch.
const (
	TurnRunning      = "running"
	TurnPendingRetry = "pending_retry"
	TurnDone         = "done"
	TurnExpired      = "expired"
)

// The ordered declaration is what makes the expiry sweep a time comparison
// rather than a width comparison (BUGS L97).
func init() {
	objstore.OrderedAttr(TurnContexts, AttrTurnStartedAt, tsWidth)
	objstore.OrderedAttr(TurnContexts, "next_attempt_at", tsWidth)
}

// TurnContext is a turn's bound run-start context.
type TurnContext struct {
	Revision               string `json:"-"`
	AttemptID              string
	InputLast              string
	ProviderFailureKind    string `json:"-"`
	ProviderFailureAttempt string
	TurnID                 string
	StartedAt              time.Time
	Folder                 string
	Topic                  string
	ChatJID                string
	Trigger                string
	TriggerMsgID           string
	ReturnTo               string
	State                  string
	RunID                  string
	SessionID              string
	RunReturned            bool
	RetryCount             int
	// Addressed: a person put a question to the folder and is owed an answer.
	// False for a turn bound before the attribute existed.
	Addressed     bool
	Nudged        int
	InputKeys     []objstore.Key
	AmbientKeys   []objstore.Key
	NextAttemptAt time.Time
	FailureCause  string
	StatusOwed    string
}

// turnKey is the coordinate of one turn.
func turnKey(turnID string) (objstore.Key, error) {
	if turnID == "" {
		return objstore.Key{}, fmt.Errorf("turn context carries no turn_id, which is its " +
			"coordinate")
	}
	return objstore.Key{Partition: OwnerRoutd, Sort: turnID}, nil
}

// turnFrom reads one item back.
func turnFrom(it objstore.Item) (TurnContext, error) {
	tc := TurnContext{
		Revision:               it.Attrs[objstore.IndexRevision],
		AttemptID:              it.Attrs["attempt_id"],
		InputLast:              it.Attrs["input_last"],
		ProviderFailureAttempt: it.Attrs["provider_failure_attempt"],
		TurnID:                 it.Key.Sort,
		Folder:                 it.Attrs[attrTurnFolder],
		Topic:                  it.Attrs[attrTurnTopic],
		ChatJID:                it.Attrs[attrTurnChatJID],
		Trigger:                it.Attrs[attrTurnTrigger],
		TriggerMsgID:           it.Attrs[attrTurnTriggerMsg],
		ReturnTo:               it.Attrs[attrTurnReturnTo],
		State:                  it.Attrs[attrTurnState],
		RunID:                  it.Attrs[attrTurnRunID],
		SessionID:              it.Attrs["session_id"],
		RunReturned:            it.Attrs[attrTurnRunReturned] == flagSet,
		Addressed:              it.Attrs[attrTurnAddressed] == flagSet,
	}
	if kind, present := it.Attrs["provider_failure_kind"]; present {
		if kind != "transient" && kind != "permanent" {
			return TurnContext{}, fmt.Errorf("invalid provider failure kind %q", kind)
		}
		tc.ProviderFailureKind = kind
	}
	tc.StartedAt, _ = time.Parse(time.RFC3339Nano, it.Attrs[AttrTurnStartedAt])
	tc.RetryCount, _ = strconv.Atoi(it.Attrs[attrTurnRetryCount])
	tc.Nudged, _ = strconv.Atoi(it.Attrs[attrTurnNudged])
	_ = json.Unmarshal([]byte(it.Attrs["input_keys"]), &tc.InputKeys)
	_ = json.Unmarshal([]byte(it.Attrs["ambient_keys"]), &tc.AmbientKeys)
	tc.NextAttemptAt, _ = time.Parse(time.RFC3339Nano, it.Attrs["next_attempt_at"])
	tc.FailureCause = it.Attrs["failure_cause"]
	tc.StatusOwed = it.Attrs["status_owed"]
	return tc, nil
}

// OpenTurnContext binds a turn to the (folder, topic, chat) it came from, so a
// late callback carrying only a turn id can resolve its target. returnTo is
// the delegation return address: when set, the callback surface delivers
// there instead of to the child folder's JID.
//
// It answers live=false WHEN THE TURN IS ALREADY DONE, live or archived, the duplicate-output
// guard: when an earlier batch finishes and a later batch in the same poll
// steers, the cursor does not advance and the next poll re-feeds the
// completed batch. The decision is the write's own condition, not a read: the
// create commits when nothing has bound this turn, and its refusal sends the
// caller to the conditional update.
func (s *Store) OpenTurnContext(turnID, folder, topic, chatJID, trigger, returnTo string, admission *TurnAdmission) (bool, error) {
	key, err := turnKey(turnID)
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	binding, checks, claim, err := s.prepareTurnBinding(ctx, TurnContext{TurnID: turnID, Folder: folder, Topic: topic, ChatJID: chatJID, Trigger: trigger, ReturnTo: returnTo}, admission)
	if err != nil {
		return false, err
	}
	group, err := groupKey(folder)
	if err != nil {
		return false, err
	}
	bound := binding.Attrs
	if admission != nil && admission.Controlled {
		controlChecks, controlWrites := controlAdmission(admission.ControlBefore, admission.ControlAfter)
		checks = append(checks, controlChecks...)
		claim = append(claim, controlWrites...)
	}
	fresh := map[string]string{AttrTurnStartedAt: core.NowTS()}
	for k, v := range bound {
		fresh[k] = v
	}
	put := objstore.Write{
		Op: objstore.Put, Entity: TurnContexts, Key: key, Attrs: fresh,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}
	unarchived := objstore.Check{Entity: TurnArchive, Key: key,
		Cond: objstore.Cond{Item: objstore.ItemAbsent}}
	opened, err := s.TryWriteEntities(ctx, slices.Concat(checks, []objstore.Check{unarchived}),
		slices.Concat(claim, []objstore.Write{put})...)
	if err != nil {
		return false, fmt.Errorf("bind turn %s: %w", turnID, err)
	}
	if opened {
		return true, nil
	}
	if err := s.checkAdmissionGroup(ctx, group); err != nil {
		return false, err
	}
	prior, exists, err := s.itemAt(ctx, TurnContexts, key)
	if err != nil {
		return false, err
	}
	if !exists {
		archived, ok, err := s.itemAt(ctx, TurnArchive, key)
		if err != nil {
			return false, err
		}
		if ok && archived.Attrs[attrTurnState] == TurnDone {
			return false, nil
		}
		if ok {
			opened, err := s.TryWriteEntities(ctx, checks, slices.Concat(claim, []objstore.Write{put})...)
			if err != nil || opened {
				return opened, err
			}
		}
	}
	if exists && prior.Attrs[attrTurnState] == TurnDone {
		return false, nil
	}
	// A re-dispatch REPLACES the binding and clears the run-returned flag in
	// one write: a turn re-opened with the previous attempt's flag still set
	// answers every late callback with turn_done. The empty fields of `bound`
	// are removed rather than left: a stale return address would deliver the
	// next answer to the previous delegator.
	binding.Cond = objstore.Cond{Where: []objstore.Cmp{
		{Attr: attrTurnState, Op: objstore.Ne, Value: TurnDone},
		{Attr: "next_attempt_at", Op: objstore.Absent},
	}}
	live, err := s.TryWriteEntities(ctx, checks, append(claim, binding)...)
	if err != nil {
		return false, fmt.Errorf("re-bind turn %s: %w", turnID, err)
	}
	if !live {
		if err := s.checkAdmissionGroup(ctx, group); err != nil {
			return false, err
		}
		return false, ErrTurnDeferred
	}
	return true, nil
}

func (s *Store) prepareTurnBinding(ctx context.Context, binding TurnContext,
	admission *TurnAdmission) (objstore.Write, []objstore.Check, []objstore.Write, error) {
	key, err := turnKey(binding.TurnID)
	if err != nil {
		return objstore.Write{}, nil, nil, err
	}
	group, err := groupKey(binding.Folder)
	if err != nil {
		return objstore.Write{}, nil, nil, err
	}
	bound := map[string]string{attrTurnState: TurnRunning, "attempt_id": rand.Text()}
	if admission != nil {
		if admission.AttemptID != "" {
			bound["attempt_id"] = admission.AttemptID
		}
		setAttr(bound, "input_last", admission.InputLast)
		if admission.InputKeys != nil {
			input, err := json.Marshal(admission.InputKeys)
			if err != nil {
				return objstore.Write{}, nil, nil, err
			}
			bound["input_keys"] = string(input)
		}
		if admission.AmbientKeys != nil {
			ambient, err := json.Marshal(admission.AmbientKeys)
			if err != nil {
				return objstore.Write{}, nil, nil, err
			}
			bound["ambient_keys"] = string(ambient)
		}
		setFlag(bound, attrTurnAddressed, admission.Addressed)
		setAttr(bound, attrTurnTriggerMsg, admission.TriggerMsgID)
	}
	setAttr(bound, attrTurnFolder, binding.Folder)
	setAttr(bound, attrTurnTopic, binding.Topic)
	setAttr(bound, attrTurnChatJID, binding.ChatJID)
	setAttr(bound, attrTurnTrigger, binding.Trigger)
	setAttr(bound, attrTurnReturnTo, binding.ReturnTo)

	checks := []objstore.Check{{Entity: Groups, Key: group,
		Cond: objstore.Cond{Item: objstore.ItemPresent}}}
	var claim []objstore.Write
	if admission != nil && len(admission.InputKeys) > 0 {
		chat, err := chatKey(binding.ChatJID)
		if err != nil {
			return objstore.Write{}, nil, nil, err
		}
		_, exists, err := s.itemAt(ctx, Chats, chat)
		if err != nil {
			return objstore.Write{}, nil, nil, err
		}
		if exists {
			claim = append(claim, objstore.Write{Op: objstore.Update, Entity: Chats, Key: chat, Cond: objstore.Cond{Item: objstore.ItemPresent}})
		} else {
			checks = append(checks, objstore.Check{Entity: Chats, Key: chat, Cond: objstore.Cond{Item: objstore.ItemAbsent}})
		}
	}
	stale := append(missingAttrs(bound, attrTurnFolder, attrTurnTopic, attrTurnChatJID,
		attrTurnTrigger, attrTurnReturnTo), attrTurnRunReturned, attrTurnRunID)
	if admission != nil && !admission.Addressed {
		stale = append(stale, attrTurnAddressed)
	}
	return objstore.Write{
		Op: objstore.Update, Entity: TurnContexts, Key: key, Attrs: bound, Remove: stale,
	}, checks, claim, nil
}

func (s *Store) checkAdmissionGroup(ctx context.Context, group objstore.Key) error {
	_, exists, err := s.itemAt(ctx, Groups, group)
	if err != nil {
		return err
	}
	if !exists {
		return ErrGroupMissing
	}
	return nil
}

// missingAttrs names the attributes of `names` that attrs does not carry, so a
// merge can take them away in the same write that sets the rest.
func missingAttrs(attrs map[string]string, names ...string) []string {
	var gone []string
	for _, name := range names {
		if _, set := attrs[name]; !set {
			gone = append(gone, name)
		}
	}
	return gone
}

// TurnContextOf recovers a turn's context by turn id, and whether the turn is
// bound at all.
func (s *Store) TurnContextOf(turnID string) (TurnContext, bool) {
	tc, ok, _ := s.ReadTurnContext(context.Background(), turnID)
	return tc, ok
}

func (s *Store) ReadTurnContext(ctx context.Context, turnID string) (TurnContext, bool, error) {
	it, ok, err := s.turnItem(ctx, turnID)
	if err != nil || !ok {
		return TurnContext{}, false, err
	}
	tc, err := turnFrom(it)
	return tc, err == nil, err
}

// setTurnAttrs merges attributes into a bound turn. An Update against a turn
// nobody bound writes nothing, and that is not an error.
func (s *Store) setTurnAttrs(turnID string, attrs map[string]string, remove ...string) error {
	key, err := turnKey(turnID)
	if err != nil {
		return err
	}
	// A refusal is a turn nobody bound.
	if _, err := s.TryWriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: TurnContexts, Key: key, Attrs: attrs, Remove: remove,
	}); err != nil {
		return fmt.Errorf("update turn %s: %w", turnID, err)
	}
	return nil
}

// SetTurnTriggerMsg records the platform id of the message that triggered a
// turn: the message a threaded reply roots a new platform thread on.
func (s *Store) SetTurnTriggerMsg(turnID, msgID string) error {
	return s.setTurnAttrs(turnID, map[string]string{attrTurnTriggerMsg: msgID})
}

func (s *Store) SetTurnSessionID(turnID, sessionID string) error {
	return s.setTurnAttrs(turnID, map[string]string{"session_id": sessionID})
}

// SetTurnState flips a turn's lifecycle state.
func (s *Store) SetTurnState(turnID, state string) error {
	key, err := turnKey(turnID)
	if err != nil {
		return err
	}
	if _, err := s.writeTurn(context.Background(), nil, nil, objstore.Write{
		Op: objstore.Update, Entity: TurnContexts, Key: key,
		Attrs: map[string]string{attrTurnState: state},
	}); err != nil {
		return fmt.Errorf("update turn %s: %w", turnID, err)
	}
	return nil
}

// IncrementNudged records a handed-out delivery nudge. The caller serializes
// the turn's decision and this write under its turn lock.
func (s *Store) IncrementNudged(turnID string) error {
	tc, ok := s.TurnContextOf(turnID)
	if !ok {
		return fmt.Errorf("no turn context for turn_id")
	}
	return s.setTurnAttrs(turnID, map[string]string{attrTurnNudged: strconv.Itoa(tc.Nudged + 1)})
}

// SetTurnAddressed records whether a person put a question to the turn's folder
// (routd/README.md, "Addressed turns share one delivery decision"). The attribute
// is a set flag and false removes it, so re-dispatch clears a stale true.
func (s *Store) SetTurnAddressed(turnID string, addressed bool) error {
	key, err := turnKey(turnID)
	if err != nil {
		return err
	}
	write := objstore.Write{Op: objstore.Update, Entity: TurnContexts, Key: key}
	if addressed {
		write.Attrs = map[string]string{attrTurnAddressed: flagSet}
	} else {
		write.Remove = []string{attrTurnAddressed}
	}
	if err := s.WriteEntities(context.Background(), nil, write); err != nil {
		return fmt.Errorf("update turn %s: %w", turnID, err)
	}
	return nil
}

// SetRunReturned marks that the run request has returned for a turn, and
// records the run runed assigned when runID is not empty, in one write. After
// this a late callback is answered turn_done; before it, trailing frames from
// a still-live run stay valid even past an early submit_turn.
func (s *Store) SetRunReturned(turnID, runID string) error {
	attrs := map[string]string{attrTurnRunReturned: flagSet}
	if runID != "" {
		attrs[attrTurnRunID] = runID
	}
	return s.setTurnAttrs(turnID, attrs)
}

// SetTurnGatewayKey records the sha256 of the key the gateway minted for this
// turn: the handle that resolves a turn to its own numbers, the pointer
// arizuko keeps in place of a copy of them (routd/README.md).
func (s *Store) SetTurnGatewayKey(turnID, keyHash string) error {
	return s.setTurnAttrs(turnID, map[string]string{attrTurnGatewayKey: keyHash})
}

// TurnGatewayKey answers the key hash that metered a turn. Empty means the turn
// ran with no gateway, so no meter holds a number for it, which the cost
// endpoint reports as a 404 rather than a zero.
func (s *Store) TurnGatewayKey(turnID string) (string, error) {
	it, ok, err := s.turnItem(context.Background(), turnID)
	if err != nil || !ok {
		return "", err
	}
	return it.Attrs[attrTurnGatewayKey], nil
}

// liveTurns reads the turn_context partition, which holds only the turns not
// yet archived, and answers those keep accepts: the partition is the index.
func (s *Store) liveTurns(ctx context.Context, keep func(TurnContext) bool) ([]TurnContext, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: TurnContexts, Partition: OwnerRoutd})
	if err != nil {
		return nil, fmt.Errorf("read the live turns: %w", err)
	}
	var turns []TurnContext
	for _, it := range items {
		tc, err := turnFrom(it)
		if err != nil {
			return nil, err
		}
		if keep(tc) {
			turns = append(turns, tc)
		}
	}
	return turns, nil
}

func (s *Store) RunningTurns() ([]TurnContext, error) {
	return s.liveTurns(context.Background(), func(tc TurnContext) bool { return IsActiveTurnState(tc.State) })
}

func (s *Store) RecoverableTurns(ctx context.Context) ([]TurnContext, error) {
	return s.liveTurns(ctx, func(tc TurnContext) bool { return tc.State == TurnRunning && tc.RunReturned })
}

func (s *Store) LiveTurnsInFolder(ctx context.Context, folder string) ([]TurnContext, error) {
	return s.liveTurns(ctx, func(tc TurnContext) bool { return IsActiveTurnState(tc.State) && tc.Folder == folder })
}

func (s *Store) LiveTurnsInChat(ctx context.Context, jid string) ([]TurnContext, error) {
	return s.liveTurns(ctx, func(tc TurnContext) bool { return IsActiveTurnState(tc.State) && tc.ChatJID == jid })
}

// TurnsSince answers every turn dispatched at or after `since`, whatever state
// it reached: the operator's outcome read, over the live turns and the archive.
// A turn bound again after it expired is answered once, live.
func (s *Store) TurnsSince(since time.Time) ([]TurnContext, error) {
	ctx := context.Background()
	out, err := s.liveTurns(ctx, func(tc TurnContext) bool { return !tc.StartedAt.Before(since) })
	if err != nil {
		return nil, err
	}
	archived, err := s.archivedTurnsSince(ctx, core.TS(since))
	if err != nil {
		return nil, fmt.Errorf("read the turns archived since %s: %w", core.TS(since), err)
	}
	for _, it := range archived {
		if slices.ContainsFunc(out, func(tc TurnContext) bool { return tc.TurnID == it.Key.Sort }) {
			continue
		}
		tc, err := turnFrom(it)
		if err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, nil
}

// SweepExpiredRunning expires stale running turns without a provider refusal
// and answers how many moved. `expired` is DISTINCT
// from `done` on purpose: it stops crash recovery re-feeding the turn without
// tripping the done-guard against a legitimate re-dispatch. Each write carries
// the state it read as its own condition, so a turn that finished between the
// read and the write is left alone.
func (s *Store) SweepExpiredRunning(timeout time.Duration) (int64, error) {
	ctx := context.Background()
	cutoff := time.Now().Add(-timeout)
	turns, err := s.liveTurns(ctx, func(tc TurnContext) bool {
		return tc.State == TurnRunning && tc.StartedAt.Before(cutoff) &&
			(tc.ProviderFailureAttempt == "" || tc.ProviderFailureAttempt != tc.AttemptID)
	})
	if err != nil {
		return 0, fmt.Errorf("read the stale running turns: %w", err)
	}
	var swept int64
	for _, tc := range turns {
		key, err := turnKey(tc.TurnID)
		if err != nil {
			return swept, err
		}
		moved, err := s.writeTurn(ctx, nil, nil, objstore.Write{
			Op: objstore.Update, Entity: TurnContexts, Key: key,
			Attrs: map[string]string{attrTurnState: TurnExpired},
			Cond: objstore.Cond{Where: []objstore.Cmp{
				{Attr: attrTurnState, Op: objstore.Eq, Value: TurnRunning},
				{Attr: AttrTurnStartedAt, Op: objstore.Lt, Value: core.TS(cutoff)},
				attrIs("provider_failure_attempt", tc.ProviderFailureAttempt),
			}},
		})
		if err != nil {
			return swept, fmt.Errorf("expire turn %s: %w", tc.TurnID, err)
		}
		if moved {
			swept++
		}
	}
	return swept, nil
}

// CountTurnContexts answers how many turns are live.
func (s *Store) CountTurnContexts(ctx context.Context) (int, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: TurnContexts, Partition: OwnerRoutd,
	})
	if err != nil {
		return 0, fmt.Errorf("read the turn contexts: %w", err)
	}
	return len(items), nil
}
