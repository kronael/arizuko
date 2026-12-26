package turns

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
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/tasks"
)

// The attributes a turn item carries. `turn_id` is the coordinate.
const (
	attrTurnTopic      = "topic"
	attrTurnChatJID    = "chat_jid"
	attrTurnTrigger    = "trigger_sender"
	attrTurnTriggerMsg = "trigger_msg_id"
	attrTurnReturnTo   = "return_to"
	attrTurnRunID      = "run_id"
	attrTurnRetryCount = "retry_count"
	attrTurnGatewayKey = "gateway_key_hash"
	attrTurnAddressed  = "addressed"
	attrTurnNudged     = "nudged"
	attrTurnPrior      = "prior_cursor"
)

var ErrGroupMissing = errors.New("group is missing")

var ErrTurnDeferred = errors.New("turn is deferred")

// ErrBindingRefused is a binding write refused with no due time to wait for. It
// is transient: the chat takes the retry backoff.
var ErrBindingRefused = errors.New("write refused, a guard changed or failed")

// TurnContext is a turn's bound run-start context.
type TurnContext struct {
	Revision               string `json:"-"`
	AttemptID              string
	InputLast              string
	PriorCursor            string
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

// turnFrom reads one item back.
func turnFrom(it objstore.Item) (TurnContext, error) {
	tc := TurnContext{
		Revision:               it.Attrs[objstore.IndexRevision],
		AttemptID:              it.Attrs["attempt_id"],
		InputLast:              it.Attrs["input_last"],
		PriorCursor:            it.Attrs[attrTurnPrior],
		ProviderFailureAttempt: it.Attrs["provider_failure_attempt"],
		TurnID:                 it.Key.Sort,
		Folder:                 it.Attrs[schema.AttrTurnFolder],
		Topic:                  it.Attrs[attrTurnTopic],
		ChatJID:                it.Attrs[attrTurnChatJID],
		Trigger:                it.Attrs[attrTurnTrigger],
		TriggerMsgID:           it.Attrs[attrTurnTriggerMsg],
		ReturnTo:               it.Attrs[attrTurnReturnTo],
		State:                  it.Attrs[schema.AttrTurnState],
		RunID:                  it.Attrs[attrTurnRunID],
		SessionID:              it.Attrs["session_id"],
		RunReturned:            it.Attrs[schema.AttrTurnRunReturned] == schema.FlagSet,
		Addressed:              it.Attrs[attrTurnAddressed] == schema.FlagSet,
	}
	if kind, present := it.Attrs["provider_failure_kind"]; present {
		if kind != "transient" && kind != "permanent" {
			return TurnContext{}, fmt.Errorf("invalid provider failure kind %q", kind)
		}
		tc.ProviderFailureKind = kind
	}
	tc.StartedAt, _ = time.Parse(time.RFC3339Nano, it.Attrs[schema.AttrTurnStartedAt])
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
//
// ErrTurnDeferred means a stored due time holds the turn; a refusal of a turn
// that is not done and carries no such time is ErrBindingRefused.
func OpenTurnContext(s *store.Store, turnID, folder, topic, chatJID, trigger, returnTo string, admission *TurnAdmission) (bool, error) {
	key, err := schema.TurnKey(turnID)
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	binding, checks, claim, err := prepareTurnBinding(ctx, s, TurnContext{TurnID: turnID, Folder: folder, Topic: topic, ChatJID: chatJID, Trigger: trigger, ReturnTo: returnTo}, admission)
	if err != nil {
		return false, err
	}
	group, err := groups.GroupKey(folder)
	if err != nil {
		return false, err
	}
	bound := binding.Attrs
	if admission != nil && admission.Controlled {
		controlChecks, controlWrites := controlAdmission(admission.ControlBefore, admission.ControlAfter)
		checks = append(checks, controlChecks...)
		claim = append(claim, controlWrites...)
	}
	fresh := map[string]string{schema.AttrTurnStartedAt: core.NowTS()}
	for k, v := range bound {
		fresh[k] = v
	}
	put := objstore.Write{
		Op: objstore.Put, Entity: schema.TurnContexts, Key: key, Attrs: fresh,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}
	unarchived := objstore.Check{Entity: schema.TurnArchive, Key: key,
		Cond: objstore.Cond{Item: objstore.ItemAbsent}}
	opened, err := s.TryWriteEntities(ctx, slices.Concat(checks, []objstore.Check{unarchived}),
		slices.Concat(claim, []objstore.Write{put})...)
	if err != nil {
		return false, fmt.Errorf("bind turn %s: %w", turnID, err)
	}
	if opened {
		return true, nil
	}
	if err := checkAdmissionGroup(ctx, s, group); err != nil {
		return false, err
	}
	prior, exists, err := s.ItemAt(ctx, schema.TurnContexts, key)
	if err != nil {
		return false, err
	}
	if !exists {
		archived, ok, err := s.ItemAt(ctx, schema.TurnArchive, key)
		if err != nil {
			return false, err
		}
		if ok && archived.Attrs[schema.AttrTurnState] == schema.TurnDone {
			return false, nil
		}
		if ok {
			opened, err = s.TryWriteEntities(ctx, checks, slices.Concat(claim, []objstore.Write{put})...)
			if err != nil || opened {
				return opened, err
			}
		}
	}
	if exists && prior.Attrs[schema.AttrTurnState] == schema.TurnDone {
		return false, nil
	}
	// A re-dispatch REPLACES the binding and clears the run-returned flag in
	// one write: a turn re-opened with the previous attempt's flag still set
	// answers every late callback with turn_done. The empty fields of `bound`
	// are removed rather than left: a stale return address would deliver the
	// next answer to the previous delegator.
	binding.Cond = objstore.Cond{Where: []objstore.Cmp{
		{Attr: schema.AttrTurnState, Op: objstore.Ne, Value: schema.TurnDone},
		{Attr: "next_attempt_at", Op: objstore.Absent},
	}}
	live, err := s.TryWriteEntities(ctx, checks, append(claim, binding)...)
	if err != nil {
		return false, fmt.Errorf("re-bind turn %s: %w", turnID, err)
	}
	if !live {
		if err := checkAdmissionGroup(ctx, s, group); err != nil {
			return false, err
		}
		return false, bindingRefusal(ctx, s, key, checks, claim)
	}
	return true, nil
}

// bindingRefusal classifies a refused turn binding from reads made after it. A
// turn that finished meanwhile answers nil, the same as one found done. The
// database can move between the write and these reads, so the error reports
// what they see and names no guard as the one that refused.
func bindingRefusal(ctx context.Context, s *store.Store, key objstore.Key,
	checks []objstore.Check, claim []objstore.Write) error {
	_, turn, _, err := findTurn(ctx, s, key)
	if err != nil {
		return err
	}
	if turn.Attrs[schema.AttrTurnState] == schema.TurnDone {
		return nil
	}
	var seen []string
	if due := turn.Attrs["next_attempt_at"]; due != "" {
		if _, err := time.Parse(time.RFC3339Nano, due); err == nil {
			return ErrTurnDeferred
		}
		seen = append(seen, fmt.Sprintf("a malformed next_attempt_at %q", due))
	}
	for _, w := range claim {
		checks = append(checks, objstore.Check{Entity: w.Entity, Key: w.Key, Cond: w.Cond})
	}
	for _, c := range checks {
		it, found, err := s.ItemAt(ctx, c.Entity, c.Key)
		if err != nil {
			return err
		}
		if failed := failedCond(c.Cond, it, found); failed != "" {
			seen = append(seen, fmt.Sprintf("%s/%s %s", c.Entity, c.Key.Sort, failed))
		}
	}
	if len(seen) == 0 {
		seen = []string{"every guard holding"}
	}
	return &retry.Error{Failure: retry.Failure{Kind: "transient"},
		Err: fmt.Errorf("bind turn %s: %w; a later read sees %s", key.Sort, ErrBindingRefused, strings.Join(seen, ", "))}
}

// failedCond says how an item misses a condition, or "" when it holds. It reads
// the operators a binding's checks and claims use.
func failedCond(cond objstore.Cond, it objstore.Item, found bool) string {
	if cond.Item == objstore.ItemPresent && !found {
		return "is missing"
	}
	if cond.Item == objstore.ItemAbsent && found {
		return "already exists"
	}
	for _, cmp := range cond.Where {
		got, present := it.Attrs[cmp.Attr]
		switch {
		case cmp.Op == objstore.Eq && (!present || got != cmp.Value):
			return fmt.Sprintf("%s is %q, want %q", cmp.Attr, got, cmp.Value)
		case cmp.Op == objstore.Absent && present:
			return fmt.Sprintf("%s is %q, want none", cmp.Attr, got)
		}
	}
	return ""
}

func prepareTurnBinding(ctx context.Context, s *store.Store, binding TurnContext,
	admission *TurnAdmission) (objstore.Write, []objstore.Check, []objstore.Write, error) {
	key, err := schema.TurnKey(binding.TurnID)
	if err != nil {
		return objstore.Write{}, nil, nil, err
	}
	group, err := groups.GroupKey(binding.Folder)
	if err != nil {
		return objstore.Write{}, nil, nil, err
	}
	bound := map[string]string{schema.AttrTurnState: schema.TurnRunning, "attempt_id": rand.Text()}
	if admission != nil {
		if admission.AttemptID != "" {
			bound["attempt_id"] = admission.AttemptID
		}
		schema.SetAttr(bound, "input_last", admission.InputLast)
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
		messages.SetFlag(bound, attrTurnAddressed, admission.Addressed)
		schema.SetAttr(bound, attrTurnTriggerMsg, admission.TriggerMsgID)
	}
	schema.SetAttr(bound, schema.AttrTurnFolder, binding.Folder)
	schema.SetAttr(bound, attrTurnTopic, binding.Topic)
	schema.SetAttr(bound, attrTurnChatJID, binding.ChatJID)
	schema.SetAttr(bound, attrTurnTrigger, binding.Trigger)
	schema.SetAttr(bound, attrTurnReturnTo, binding.ReturnTo)

	checks := []objstore.Check{{Entity: schema.Groups, Key: group,
		Cond: objstore.Cond{Item: objstore.ItemPresent}}}
	var claim []objstore.Write
	if admission != nil && len(admission.InputKeys) > 0 {
		chat, err := chats.ChatKey(binding.ChatJID)
		if err != nil {
			return objstore.Write{}, nil, nil, err
		}
		_, exists, err := s.ItemAt(ctx, schema.Chats, chat)
		if err != nil {
			return objstore.Write{}, nil, nil, err
		}
		if exists {
			claim = append(claim, objstore.Write{Op: objstore.Update, Entity: schema.Chats, Key: chat, Cond: objstore.Cond{Item: objstore.ItemPresent}})
		} else {
			checks = append(checks, objstore.Check{Entity: schema.Chats, Key: chat, Cond: objstore.Cond{Item: objstore.ItemAbsent}})
		}
	}
	stale := append(schema.MissingAttrs(bound, schema.AttrTurnFolder, attrTurnTopic, attrTurnChatJID,
		attrTurnTrigger, attrTurnReturnTo), schema.AttrTurnRunReturned, attrTurnRunID)
	if admission != nil && !admission.Addressed {
		stale = append(stale, attrTurnAddressed)
	}
	return objstore.Write{
		Op: objstore.Update, Entity: schema.TurnContexts, Key: key, Attrs: bound, Remove: stale,
	}, checks, claim, nil
}

func checkAdmissionGroup(ctx context.Context, s *store.Store, group objstore.Key) error {
	_, exists, err := s.ItemAt(ctx, schema.Groups, group)
	if err != nil {
		return err
	}
	if !exists {
		return ErrGroupMissing
	}
	return nil
}

// TurnContextOf recovers a turn's context by turn id, and whether the turn is
// bound at all.
func TurnContextOf(s *store.Store, turnID string) (TurnContext, bool) {
	tc, ok, _ := ReadTurnContext(context.Background(), s, turnID)
	return tc, ok
}

func ReadTurnContext(ctx context.Context, s *store.Store, turnID string) (TurnContext, bool, error) {
	it, ok, err := turnItem(ctx, s, turnID)
	if err != nil || !ok {
		return TurnContext{}, false, err
	}
	tc, err := turnFrom(it)
	return tc, err == nil, err
}

// setTurnAttrs merges attributes into a bound turn. An Update against a turn
// nobody bound writes nothing, and that is not an error.
func setTurnAttrs(s *store.Store, turnID string, attrs map[string]string, remove ...string) error {
	key, err := schema.TurnKey(turnID)
	if err != nil {
		return err
	}
	// A refusal is a turn nobody bound.
	if _, err := s.TryWriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.TurnContexts, Key: key, Attrs: attrs, Remove: remove,
	}); err != nil {
		return fmt.Errorf("update turn %s: %w", turnID, err)
	}
	return nil
}

// SetTurnTriggerMsg records the platform id of the message that triggered a
// turn: the message a threaded reply roots a new platform thread on.
func SetTurnTriggerMsg(s *store.Store, turnID, msgID string) error {
	return setTurnAttrs(s, turnID, map[string]string{attrTurnTriggerMsg: msgID})
}

func SetTurnSessionID(s *store.Store, turnID, sessionID string) error {
	return setTurnAttrs(s, turnID, map[string]string{"session_id": sessionID})
}

// SetTurnState flips a turn's lifecycle state.
func SetTurnState(s *store.Store, turnID, state string) error {
	key, err := schema.TurnKey(turnID)
	if err != nil {
		return err
	}
	if _, err := writeTurn(context.Background(), s, nil, nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts, Key: key, Attrs: map[string]string{schema.AttrTurnState: state}}); err != nil {
		return fmt.Errorf("update turn %s: %w", turnID, err)
	}
	return nil
}

// IncrementNudged records a handed-out delivery nudge. The caller serializes
// the turn's decision and this write under its turn lock.
func IncrementNudged(s *store.Store, turnID string) error {
	tc, ok := TurnContextOf(s, turnID)
	if !ok {
		return fmt.Errorf("no turn context for turn_id")
	}
	return setTurnAttrs(s, turnID, map[string]string{attrTurnNudged: strconv.Itoa(tc.Nudged + 1)})
}

// SetTurnAddressed records whether a person put a question to the turn's folder
// (routd/README.md, "Addressed turns share one delivery decision"). The attribute
// is a set flag and false removes it, so re-dispatch clears a stale true.
func SetTurnAddressed(s *store.Store, turnID string, addressed bool) error {
	key, err := schema.TurnKey(turnID)
	if err != nil {
		return err
	}
	write := objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts, Key: key}
	if addressed {
		write.Attrs = map[string]string{attrTurnAddressed: schema.FlagSet}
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
func SetRunReturned(s *store.Store, turnID, runID string) error {
	attrs := map[string]string{schema.AttrTurnRunReturned: schema.FlagSet}
	if runID != "" {
		attrs[attrTurnRunID] = runID
	}
	return setTurnAttrs(s, turnID, attrs)
}

// SetTurnGatewayKey records the sha256 of the key the gateway minted for this
// turn: the handle that resolves a turn to its own numbers, the pointer
// arizuko keeps in place of a copy of them (routd/README.md).
func SetTurnGatewayKey(s *store.Store, turnID, keyHash string) error {
	return setTurnAttrs(s, turnID, map[string]string{attrTurnGatewayKey: keyHash})
}

// TurnGatewayKey answers the key hash that metered a turn. Empty means the turn
// ran with no gateway, so no meter holds a number for it, which the cost
// endpoint reports as a 404 rather than a zero.
func TurnGatewayKey(s *store.Store, turnID string) (string, error) {
	it, ok, err := turnItem(context.Background(), s, turnID)
	if err != nil || !ok {
		return "", err
	}
	return it.Attrs[attrTurnGatewayKey], nil
}

// liveTurns reads the turn_context partition, which holds only the turns not
// yet archived, and answers those keep accepts: the partition is the index.
func liveTurns(ctx context.Context, s *store.Store, keep func(TurnContext) bool) ([]TurnContext, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{Entity: schema.TurnContexts, Partition: schema.OwnerRoutd})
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

func RunningTurns(s *store.Store) ([]TurnContext, error) {
	return liveTurns(context.Background(), s, func(tc TurnContext) bool { return schema.IsActiveTurnState(tc.State) })
}

func RecoverableTurns(ctx context.Context, s *store.Store) ([]TurnContext, error) {
	return liveTurns(ctx, s, func(tc TurnContext) bool { return tc.State == schema.TurnRunning && tc.RunReturned })
}

func LiveTurnsInFolder(ctx context.Context, s *store.Store, folder string) ([]TurnContext, error) {
	return liveTurns(ctx, s, func(tc TurnContext) bool { return schema.IsActiveTurnState(tc.State) && tc.Folder == folder })
}

func LiveTurnsInChat(ctx context.Context, s *store.Store, jid string) ([]TurnContext, error) {
	return liveTurns(ctx, s, func(tc TurnContext) bool { return schema.IsActiveTurnState(tc.State) && tc.ChatJID == jid })
}

// TurnsSince answers every turn dispatched at or after `since`, whatever state
// it reached: the operator's outcome read, over the live turns and the archive.
// A turn bound again after it expired is answered once, live.
func TurnsSince(s *store.Store, since time.Time) ([]TurnContext, error) {
	ctx := context.Background()
	out, err := liveTurns(ctx, s, func(tc TurnContext) bool { return !tc.StartedAt.Before(since) })
	if err != nil {
		return nil, err
	}
	archived, err := archivedTurnsSince(ctx, s, core.TS(since))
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
func SweepExpiredRunning(s *store.Store, timeout time.Duration) (int64, error) {
	ctx := context.Background()
	cutoff := time.Now().Add(-timeout)
	turns, err := liveTurns(ctx, s, func(tc TurnContext) bool {
		return tc.State == schema.TurnRunning && tc.StartedAt.Before(cutoff) && (tc.ProviderFailureAttempt == "" || tc.ProviderFailureAttempt != tc.AttemptID)
	})
	if err != nil {
		return 0, fmt.Errorf("read the stale running turns: %w", err)
	}
	var swept int64
	for _, tc := range turns {
		key, err := schema.TurnKey(tc.TurnID)
		if err != nil {
			return swept, err
		}
		moved, err := writeTurn(ctx, s, nil, nil, objstore.Write{Op: objstore.Update, Entity: schema.TurnContexts, Key: key, Attrs: map[string]string{schema.AttrTurnState: schema.TurnExpired}, Cond: objstore.Cond{Where: []objstore.Cmp{{Attr: schema.AttrTurnState, Op: objstore.Eq, Value: schema.TurnRunning}, {Attr: schema.AttrTurnStartedAt, Op: objstore.Lt, Value: core.TS(cutoff)}, tasks.AttrIs("provider_failure_attempt", tc.ProviderFailureAttempt)}}})
		if err != nil {
			return swept, fmt.Errorf("expire turn %s: %w", tc.TurnID, err)
		}
		if moved {
			swept++
		}
	}
	return swept, nil
}
