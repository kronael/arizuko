package onboarding

// onboarding.go holds every read and write of `onboarding` and
// `onboarding_gates`: one item per unrouted chat waiting to be let in, and one
// item per admission gate.
//
// The partition is schema.OwnerOnbod because both tables are registered resreg
// resources and resreg.SubsystemOnbod IS schema.OwnerOnbod; a second spelling
// would empty `arizuko dump` without any read failing. Every read examines
// the whole collection (45 admission rows fleet-wide, 2026-09-07; no drainage
// but DenyOnboarding), because eight of the ten reads select by an attribute.
//
// THE TIMESTAMPS ARE 20 BYTES AND THAT IS DECLARED, not re-rendered: every
// live value is time.RFC3339 of a UTC time, and widening them would move every
// checksum for nothing. The declaration is what makes `prompted_at <`,
// `queued_at <` and `admitted_at >=` time comparisons, because they are BYTE
// comparisons (BUGS L97).

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

const (
	statusRefused = "refused"
)

// onboardingKey is the coordinate of one admission. An empty jid is refused:
// every such row would address one item.
func onboardingKey(jid string) (objstore.Key, error) {
	if jid == "" {
		return objstore.Key{}, errors.New("onboarding row carries no jid, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerOnbod, Sort: jid}, nil
}

func gateKey(gate string) (objstore.Key, error) {
	if gate == "" {
		return objstore.Key{}, errors.New("gate row carries no gate, which is its coordinate")
	}
	return objstore.Key{Partition: schema.OwnerOnbod, Sort: gate}, nil
}

// InsertOnboarding requires an inbound sender and preserves existing senders
// and admission verdicts. A route miss can re-arm an awaiting greeting after
// PairingTTL, or when the row's sender first becomes known. It returns true
// only when this call created the row.
func InsertOnboarding(s *store.Store, jid, sender string) (bool, error) {
	if sender == "" {
		return false, errors.New("onboarding row carries no sender")
	}
	key, err := onboardingKey(jid)
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	now := time.Now().UTC()
	created, err := s.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Put, Entity: schema.Onboarding, Key: key,
		Attrs: map[string]string{
			schema.AttrOnbStatus:  schema.StatusAwaitingMessage,
			schema.AttrOnbSender:  sender,
			schema.AttrOnbCreated: schema.OnbodTS(now),
		},
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	})
	if err != nil {
		return false, fmt.Errorf("record %s as awaiting onboarding: %w", jid, err)
	}
	if created {
		return true, nil
	}
	if err := BackfillOnboardingSender(s, jid, sender); err != nil {
		return false, err
	}
	// `prompted_at <` already excludes a row that was never greeted: a
	// comparison against an absent attribute is not TRUE on either engine. A
	// refusal is that guard holding.
	if _, err := s.TryWriteEntities(ctx, nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Onboarding, Key: key,
		Remove: []string{schema.AttrOnbPromptedAt, "_prompt_id", "_prompt_queued", "_prompt_retry_at"},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: schema.StatusAwaitingMessage},
			{Attr: schema.AttrOnbPromptedAt, Op: objstore.Lt, Value: schema.OnbodTS(now.Add(-PairingTTL))},
		}},
	}); err != nil {
		return false, fmt.Errorf("re-arm the greeting for %s: %w", jid, err)
	}
	return false, nil
}

// BackfillOnboardingSender preserves resolved senders and admission verdicts.
// Awaiting rows receive a fresh greeting when their sender becomes known.
func BackfillOnboardingSender(s *store.Store, jid, sender string) error {
	if sender == "" {
		return errors.New("onboarding row carries no sender")
	}
	key, err := onboardingKey(jid)
	if err != nil {
		return err
	}
	w := objstore.Write{
		Op: objstore.Update, Entity: schema.Onboarding, Key: key,
		Attrs:  map[string]string{schema.AttrOnbSender: sender},
		Remove: []string{schema.AttrOnbPromptedAt, "_prompt_id", "_prompt_queued", "_prompt_retry_at"},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: schema.AttrOnbSender, Op: objstore.Absent},
			{Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: schema.StatusAwaitingMessage},
		}},
	}
	filled, err := s.TryWriteEntities(context.Background(), nil, w)
	if err != nil {
		return fmt.Errorf("fill onboarding sender for %s: %w", jid, err)
	}
	if filled {
		return nil
	}
	w.Remove = nil
	w.Cond.Where = []objstore.Cmp{{Attr: schema.AttrOnbSender, Op: objstore.Absent}}
	// A refusal means the sender is recorded or the row was removed.
	if _, err := s.TryWriteEntities(context.Background(), nil, w); err != nil {
		return fmt.Errorf("fill onboarding sender for %s: %w", jid, err)
	}
	return nil
}

type OnboardingGate struct {
	Gate        string
	LimitPerDay int
	Enabled     bool
}

func gateFrom(it objstore.Item) (OnboardingGate, error) {
	limit, err := schema.IntAttr(schema.OnboardingGates, it, schema.AttrGateLimitPerDay)
	if err != nil {
		return OnboardingGate{}, err
	}
	enabled, err := schema.IntAttr(schema.OnboardingGates, it, schema.AttrGateEnabled)
	if err != nil {
		return OnboardingGate{}, err
	}
	return OnboardingGate{Gate: it.Key.Sort, LimitPerDay: limit, Enabled: enabled != 0}, nil
}

// ListGates reads every gate, in key order.
func ListGates(s *store.Store) ([]OnboardingGate, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.OnboardingGates, Partition: schema.OwnerOnbod,
	})
	if err != nil {
		return nil, fmt.Errorf("read the gates: %w", err)
	}
	var out []OnboardingGate
	for _, it := range items {
		g, err := gateFrom(it)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// EnabledGates reads the gates that admit: the set onbod's admission tick and
// its first-world verdict both ask for.
func EnabledGates(s *store.Store) ([]OnboardingGate, error) {
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.OnboardingGates, Partition: schema.OwnerOnbod,
		Where: []objstore.Cmp{{Attr: schema.AttrGateEnabled, Op: objstore.Eq, Value: "1"}},
	})
	if err != nil {
		return nil, fmt.Errorf("read the enabled gates: %w", err)
	}
	var out []OnboardingGate
	for _, it := range items {
		g, err := gateFrom(it)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// Gate reads one gate by key. (zero, false) when the instance has none by that
// name.
func Gate(s *store.Store, gate string) (OnboardingGate, bool, error) {
	key, err := gateKey(gate)
	if err != nil {
		return OnboardingGate{}, false, err
	}
	items, err := s.Obj().Query(context.Background(), objstore.Query{
		Entity: schema.OnboardingGates, Partition: key.Partition,
		Key: objstore.KeyPredicate{Op: objstore.ExactKey, Value: key.Sort},
	})
	if err != nil {
		return OnboardingGate{}, false, fmt.Errorf("read gate %s: %w", gate, err)
	}
	if len(items) == 0 {
		return OnboardingGate{}, false, nil
	}
	g, err := gateFrom(items[0])
	if err != nil {
		return OnboardingGate{}, false, err
	}
	return g, true, nil
}

// SetGateInto buffers ONE gate change on the caller's write set: a batch may
// name each item once, and both halves address the same gate. limitPerDay 0
// leaves the limit alone and enabled nil leaves enablement alone, the
// tri-state `PUT /v1/gates/<gate>` carries.
//
// A call that sets the limit CREATES the gate, so it is a Merge and refuses
// nothing; `enabled` is an Init there, because a caller that came to set the
// limit must not re-enable a gate the operator disabled. A call that only
// flips the flag must FIND the gate, so it is an Update, and refused is the
// "no such gate": dropping it answered 200 over zero rows (BUGS L268).
func SetGateInto(s *store.Store, ws *store.WriteSet, gate string, limitPerDay int, enabled *bool,
	refused error) error {
	if limitPerDay <= 0 {
		if enabled == nil {
			return nil
		}
		w, err := gateEnableWrite(gate, *enabled)
		if err != nil {
			return err
		}
		return ws.AddGuarded(refused, w)
	}
	w, err := gateUpsert(gate, limitPerDay)
	if err != nil {
		return err
	}
	if enabled != nil {

		flip, ferr := gateEnableWrite(gate, *enabled)
		if ferr != nil {
			return ferr
		}
		maps.Copy(w.Attrs, flip.Attrs)
		delete(w.Init, schema.AttrGateEnabled)
	}
	ws.Add(w)
	return nil
}

func gateUpsert(gate string, limitPerDay int) (objstore.Write, error) {
	key, err := gateKey(gate)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Merge, Entity: schema.OnboardingGates, Key: key,
		Attrs: map[string]string{schema.AttrGateLimitPerDay: strconv.Itoa(limitPerDay)},
		Init:  map[string]string{schema.AttrGateEnabled: "1"},
	}, nil
}

// gateEnableWrite renders one flip of the flag. The Update is the must-exist
// half: a gate that is not there refuses, and that refusal is the 404 (BUGS
// L268).
func gateEnableWrite(gate string, enabled bool) (objstore.Write, error) {
	key, err := gateKey(gate)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{
		Op: objstore.Update, Entity: schema.OnboardingGates, Key: key,
		Attrs: map[string]string{schema.AttrGateEnabled: strconv.Itoa(store.Btoi(enabled))},
	}, nil
}

// DeleteGateInto buffers one gate's removal on the caller's write set.
// Unconditional: asking twice is the same answer.
func DeleteGateInto(s *store.Store, ws *store.WriteSet, gate string) error {
	w, err := gateDeleteWrite(gate)
	if err != nil {
		return err
	}
	ws.Add(w)
	return nil
}

func gateDeleteWrite(gate string) (objstore.Write, error) {
	key, err := gateKey(gate)
	if err != nil {
		return objstore.Write{}, err
	}
	return objstore.Write{Op: objstore.Delete, Entity: schema.OnboardingGates, Key: key}, nil
}

// PutGate is gateUpsert with an audit row of its own, for the CLI and the chat
// command.
func PutGate(s *store.Store, gate string, limitPerDay int) error {
	return s.WriteAudited(func() ([]objstore.Write, audit.Event, error) {
		w, err := gateUpsert(gate, limitPerDay)
		if err != nil {
			return nil, audit.Event{}, err
		}
		ev := s.AuditEvent(audit.CategoryMutation, "gate.set", "onboarding_gates/"+gate, "")
		ev.ParamsSummary = map[string]any{"gate": gate, "limit_per_day": limitPerDay}
		return []objstore.Write{w}, ev, nil
	})
}

// DeleteGate is gateDeleteWrite with an audit row of its own.
func DeleteGate(s *store.Store, gate string) error {
	return s.WriteAudited(func() ([]objstore.Write, audit.Event, error) {
		w, err := gateDeleteWrite(gate)
		if err != nil {
			return nil, audit.Event{}, err
		}
		return []objstore.Write{w}, s.AuditEvent(audit.CategoryMutation, "gate.delete", "onboarding_gates/"+gate, ""), nil
	})
}

// EnableGate is gateEnableWrite with an audit row of its own.
func EnableGate(s *store.Store, gate string, enabled bool) error {
	return s.WriteAudited(func() ([]objstore.Write, audit.Event, error) {
		w, err := gateEnableWrite(gate, enabled)
		if err != nil {
			return nil, audit.Event{}, err
		}
		ev := s.AuditEvent(audit.CategoryMutation, "gate.set", "onboarding_gates/"+gate, "")
		ev.ParamsSummary = map[string]any{"enabled": enabled}
		return []objstore.Write{w}, ev, nil
	})
}

// OnboardingRow is one row from the onboarding admission table, and one row of
// the archive's onboarding document; it carries no credential (BUGS F40). The
// archive is the only lane that carries admissions: `onboarding` is
// SkipApplyRebuild (runtime state, never declared in a manifest), and
// rederiving is impossible, because routeMiss advances agent_cursor past a
// route-missed message whether or not the admission insert succeeded (a
// deliberate fail-forward). Work, the in-flight prompt state, rides the
// archive and never the JSON face.
type OnboardingRow struct {
	JID        string            `json:"jid" yaml:"jid"`
	Sender     string            `json:"sender,omitempty" yaml:"sender,omitempty"`
	Status     string            `json:"status" yaml:"status"`
	UserSub    string            `json:"user_sub,omitempty" yaml:"user_sub,omitempty"`
	Gate       string            `json:"gate,omitempty" yaml:"gate,omitempty"`
	Created    string            `json:"created" yaml:"created"`
	PromptedAt string            `json:"prompted_at,omitempty" yaml:"prompted_at,omitempty"`
	QueuedAt   string            `json:"queued_at,omitempty" yaml:"queued_at,omitempty"`
	AdmittedAt string            `json:"admitted_at,omitempty" yaml:"admitted_at,omitempty"`
	Work       map[string]string `json:"-" yaml:"work,omitempty"`
}

var onboardingWorkAttrs = []string{"_prompt_id", "_prompt_retry_at", "_prompt_queued", "_notice_id", "_notice_retry_at", "_notice_queued", "_notice_at", "_notice_state"}

func onboardingFrom(it objstore.Item) OnboardingRow {
	r := OnboardingRow{
		JID:        it.Key.Sort,
		Sender:     it.Attrs[schema.AttrOnbSender],
		Status:     it.Attrs[schema.AttrOnbStatus],
		UserSub:    it.Attrs[schema.AttrOnbUserSub],
		Gate:       it.Attrs[schema.AttrOnbGate],
		Created:    it.Attrs[schema.AttrOnbCreated],
		PromptedAt: it.Attrs[schema.AttrOnbPromptedAt],
		QueuedAt:   it.Attrs[schema.AttrOnbQueuedAt],
		AdmittedAt: it.Attrs[schema.AttrOnbAdmittedAt],
	}
	for _, name := range onboardingWorkAttrs {
		if value := it.Attrs[name]; value != "" {
			if r.Work == nil {
				r.Work = map[string]string{}
			}
			r.Work[name] = value
		}
	}
	return r
}

func onboardingPut(r OnboardingRow) (objstore.Write, error) {
	key, err := onboardingKey(r.JID)
	if err != nil {
		return objstore.Write{}, err
	}
	attrs := map[string]string{}
	schema.SetAttr(attrs, schema.AttrOnbSender, r.Sender)
	schema.SetAttr(attrs, schema.AttrOnbStatus, r.Status)
	schema.SetAttr(attrs, schema.AttrOnbCreated, r.Created)
	schema.SetAttr(attrs, schema.AttrOnbUserSub, r.UserSub)
	schema.SetAttr(attrs, schema.AttrOnbGate, r.Gate)
	schema.SetAttr(attrs, schema.AttrOnbPromptedAt, r.PromptedAt)
	schema.SetAttr(attrs, schema.AttrOnbQueuedAt, r.QueuedAt)
	schema.SetAttr(attrs, schema.AttrOnbAdmittedAt, r.AdmittedAt)
	for name, value := range r.Work {
		if !slices.Contains(onboardingWorkAttrs, name) {
			return objstore.Write{}, fmt.Errorf("unknown onboarding work attribute %q", name)
		}
		schema.SetAttr(attrs, name, value)
	}
	return objstore.Write{
		Op: objstore.Put, Entity: schema.Onboarding, Key: key, Attrs: attrs,
	}, nil
}

func readOnboarding(ctx context.Context, s *store.Store, where ...objstore.Cmp) ([]OnboardingRow, error) {
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.Onboarding, Partition: schema.OwnerOnbod, Where: where,
	})
	if err != nil {
		return nil, fmt.Errorf("read the admissions: %w", err)
	}
	out := make([]OnboardingRow, 0, len(items))
	for _, it := range items {
		out = append(out, onboardingFrom(it))
	}
	return out, nil
}

// ListOnboarding returns onboarding rows, optionally filtered by status,
// ordered by created DESC (an attribute's order, applied here). The setup
// link is not in this projection: the bearer lives solely in the link the
// user was sent (Z3, BUGS F40). A stable sort makes two rows created in one
// second come back in a fixed order.
func ListOnboarding(s *store.Store, statusFilter string) ([]OnboardingRow, error) {
	var where []objstore.Cmp
	if statusFilter != "" {
		where = append(where, objstore.Cmp{Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: statusFilter})
	}
	out, err := readOnboarding(context.Background(), s, where...)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}

// QueuedJIDs names the chats queued behind one gate, oldest first, at most
// limit of them: the batch a gate's remaining daily quota admits.
func QueuedJIDs(s *store.Store, gate string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	refs, err := s.Obj().Query(context.Background(), objstore.Query{Entity: objstore.IndexEntity, Partition: schema.IndexPartition("onboarding/queue", gate)})
	if err != nil {
		return nil, err
	}
	sort.Slice(refs, func(i, j int) bool {
		a, _, _ := strings.Cut(refs[i].Key.Sort, schema.KeySep)
		b, _, _ := strings.Cut(refs[j].Key.Sort, schema.KeySep)
		if a == b {
			return refs[i].Attrs["source_sort"] < refs[j].Attrs["source_sort"]
		}
		return a < b
	})
	ids := make([]string, 0, min(limit, len(refs)))
	for _, ref := range refs[:min(limit, len(refs))] {
		ids = append(ids, ref.Attrs["source_sort"])
	}
	return ids, nil
}

// QueuedAdmission answers which gate is holding a user and since when.
// (zero, false) when the user is not queued.
func QueuedAdmission(s *store.Store, userSub string) (OnboardingRow, bool, error) {
	rows, err := indexedOnboarding(context.Background(), s, schema.IndexPartition("onboarding/queued_user", userSub))
	if err != nil || len(rows) == 0 {
		return OnboardingRow{}, false, err
	}
	return rows[0], true, nil
}

// ApprovedAdmissions counts a user's approved admissions: the second authority
// an admitted stranger holds to create a first world (onbod/README.md).
func ApprovedAdmissions(s *store.Store, userSub string) (int, error) {
	rows, err := s.Obj().Query(context.Background(), objstore.Query{Entity: objstore.IndexEntity, Partition: schema.IndexPartition("onboarding/approved_user", userSub)})
	return len(rows), err
}

// QueuePosition counts the chats queued behind one gate AHEAD of queuedAt: the
// number the queue page turns into a position and an ETA. A byte comparison
// on a declared 20-byte attribute (file header).
func QueuePosition(s *store.Store, gate, queuedAt string) (int, error) {
	rows, err := s.Obj().Query(context.Background(), objstore.Query{Entity: objstore.IndexEntity, Partition: schema.IndexPartition("onboarding/queue", gate), Key: objstore.KeyPredicate{Op: objstore.LtKey, Value: queuedAt}})
	return len(rows), err
}

// AdmittedInWindow counts one gate's admissions inside a half-open instant
// range: today's quota, so a backlog queued on a prior day does not evade it.
func AdmittedInWindow(s *store.Store, gate, from, to string) (int, error) {
	start, err := time.Parse(time.RFC3339, from)
	if err != nil {
		return 0, err
	}
	end, err := time.Parse(time.RFC3339, to)
	if err != nil {
		return 0, err
	}
	n := 0
	for day := start.UTC().Truncate(24 * time.Hour); day.Before(end); day = day.Add(24 * time.Hour) {
		refs, err := s.Obj().Query(context.Background(), objstore.Query{Entity: objstore.IndexEntity,
			Partition: schema.IndexPartition("onboarding/admitted", gate, day.Format("2006-01-02")),
			Key:       objstore.KeyPredicate{Op: objstore.GeKey, Value: from}})
		if err != nil {
			return 0, err
		}
		for _, ref := range refs {
			if ref.Key.Sort < to {
				n++
			}
		}
	}
	return n, nil
}

// ClaimOnboardingPrompt stamps the instant a chat was greeted, and only when it
// has not been. The condition IS the claim: two overlapping poll ticks cannot
// both win one jid. The instant is rendered here rather than passed in, so the
// declared width and the layout stay in one place.
func ClaimOnboardingPrompt(s *store.Store, jid string) (bool, error) {
	key, err := onboardingKey(jid)
	if err != nil {
		return false, err
	}
	claimed, err := s.TryWriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Onboarding, Key: key,
		Attrs: map[string]string{schema.AttrOnbPromptedAt: schema.OnbodTS(time.Now()), "_prompt_id": core.MsgID("onboarding"), "_prompt_retry_at": core.TS(time.Now())},
		Cond: objstore.Cond{Where: []objstore.Cmp{
			{Attr: schema.AttrOnbPromptedAt, Op: objstore.Absent},
			{Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: schema.StatusAwaitingMessage},
			{Attr: schema.AttrOnbUserSub, Op: objstore.Absent},
		}},
	})
	if err != nil {
		return false, fmt.Errorf("claim the greeting for %s: %w", jid, err)
	}
	return claimed, nil
}

// QueueOnboarding records that a gate matched and the chat is waiting its turn.
func QueueOnboarding(s *store.Store, jid, userSub, gate string) error {
	return setOnboarding(s, jid, "queue", map[string]string{schema.AttrOnbStatus: schema.StatusQueued, schema.AttrOnbUserSub: userSub, schema.AttrOnbGate: gate, schema.AttrOnbQueuedAt: schema.OnbodTS(time.Now())})
}

// RefuseOnboarding records that no gate matched. Terminal: user_sub is stamped
// so observePairings stops admitting the row and the refusal is sent exactly once.
func RefuseOnboarding(s *store.Store, jid, userSub string) error {
	return setOnboarding(s, jid, "refuse", map[string]string{schema.AttrOnbStatus: statusRefused, schema.AttrOnbUserSub: userSub})
}

// AdmitOnboarding records the admission of a paired chat on an instance with no
// gate configured. It is not ApproveOnboarding: that one is the OPERATOR's
// fast-path and must leave user_sub alone, because the operator approving a
// row says nothing about who the chat belongs to.
func AdmitOnboarding(s *store.Store, jid, userSub string) error {
	return setOnboarding(s, jid, "admit", map[string]string{schema.AttrOnbStatus: schema.StatusApproved, schema.AttrOnbUserSub: userSub, schema.AttrOnbAdmittedAt: schema.OnbodTS(time.Now())})
}

// PairApprovedOnboarding stamps the pairing's user_sub on a row the operator
// approved before its person paired. The row stays approved.
func PairApprovedOnboarding(s *store.Store, jid, userSub string) error {
	key, err := onboardingKey(jid)
	if err != nil {
		return err
	}
	// A refused verdict means the row has its person already or is approved no
	// more; the next poll reads it again.
	if _, err := s.TryWriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Onboarding, Key: key,
		Attrs: map[string]string{schema.AttrOnbUserSub: userSub},
		Cond:  objstore.Cond{Where: []objstore.Cmp{{Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: schema.StatusApproved}, {Attr: schema.AttrOnbUserSub, Op: objstore.Absent}}},
	}); err != nil {
		return fmt.Errorf("pair %s: %w", jid, err)
	}
	return nil
}

func setOnboarding(s *store.Store, jid, what string, attrs map[string]string) error {
	key, err := onboardingKey(jid)
	if err != nil {
		return err
	}
	var remove []string
	if status := attrs[schema.AttrOnbStatus]; status == schema.StatusQueued || status == statusRefused {
		attrs["_notice_id"], attrs["_notice_state"] = core.MsgID("onboarding-notice"), status
		attrs["_notice_at"], attrs["_notice_retry_at"] = core.NowTS(), core.NowTS()
		remove = []string{"_notice_queued"}
	}
	// A refused verdict belongs to a row an operator already resolved.
	if _, err := s.TryWriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Onboarding, Key: key, Attrs: attrs, Remove: remove,
		Cond: objstore.Cond{Where: []objstore.Cmp{{Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: schema.StatusAwaitingMessage}, {Attr: schema.AttrOnbUserSub, Op: objstore.Absent}}},
	}); err != nil {
		return fmt.Errorf("%s %s: %w", what, jid, err)
	}
	return nil
}

// ApproveOnboarding sets a row to approved immediately: the operator fast-path,
// bypassing the gate's daily limit. An error when the row does not exist: the
// refusal an Update reports for a missing item IS that answer.
func ApproveOnboarding(s *store.Store, jid string) error {
	approved, err := s.TryWriteAudited(func() ([]objstore.Write, audit.Event, error) {
		key, err := onboardingKey(jid)
		if err != nil {
			return nil, audit.Event{}, err
		}
		w := objstore.Write{
			Op: objstore.Update, Entity: schema.Onboarding, Key: key,
			Attrs: map[string]string{
				schema.AttrOnbStatus:     schema.StatusApproved,
				schema.AttrOnbAdmittedAt: schema.OnbodTS(time.Now()),
			},
		}
		return []objstore.Write{w}, audit.Event{
			Category: audit.CategoryMutation, Action: "onboarding.approve",
			Actor: "operator", Surface: audit.SurfaceREST,
			Resource: "onboarding/" + jid, Outcome: audit.OutcomeOK,
		}, nil
	})
	if err != nil {
		return err
	}
	if !approved {
		return fmt.Errorf("onboarding row not found: %s", jid)
	}
	return nil
}

// DenyOnboarding deletes the onboarding row for jid (operator deny).
func DenyOnboarding(s *store.Store, jid string) error {
	return s.WriteAudited(func() ([]objstore.Write, audit.Event, error) {
		key, err := onboardingKey(jid)
		if err != nil {
			return nil, audit.Event{}, err
		}
		w := objstore.Write{Op: objstore.Delete, Entity: schema.Onboarding, Key: key}
		return []objstore.Write{w}, audit.Event{
			Category: audit.CategoryMutation, Action: "onboarding.deny",
			Actor: "operator", Surface: audit.SurfaceREST,
			Resource: "onboarding/" + jid, Outcome: audit.OutcomeOK,
		}, nil
	})
}

// RepromptOnboarding resets an onboarding row to awaiting_message so the next
// poll tick greets it again: the operator's cooldown BYPASS. A FULL reset,
// admission verdict included: the observer only advances a row with no
// user_sub, so a leftover verdict would re-greet the chat and never admit it
// (BUGS O1). ONE write: Attrs and Remove are one document expression, so the
// five attributes go together; five writes could leave one behind, which is
// O1. The pairing edge is untouched: it is the user's consent, not admission
// state.
func RepromptOnboarding(s *store.Store, jid string) error {
	key, err := onboardingKey(jid)
	if err != nil {
		return err
	}
	if err := s.WriteEntities(context.Background(), nil, objstore.Write{
		Op: objstore.Update, Entity: schema.Onboarding, Key: key,
		Attrs: map[string]string{schema.AttrOnbStatus: schema.StatusAwaitingMessage},
		Remove: []string{
			schema.AttrOnbPromptedAt, schema.AttrOnbUserSub, schema.AttrOnbGate, "_prompt_id", "_prompt_queued", "_prompt_retry_at",
			schema.AttrOnbQueuedAt, schema.AttrOnbAdmittedAt,
		},
	}); err != nil {
		return fmt.Errorf("reprompt %s: %w", jid, err)
	}
	return nil
}

// ExportOnboarding reads every admission row, in jid order (the coordinate's).
// It rides the same off-by-default gate as route_tokens and invites: importing
// admission verdicts onto a live instance is a merge, not a restore.
func ExportOnboarding(ctx context.Context, s *store.Store) ([]OnboardingRow, error) {
	return readOnboarding(ctx, s)
}

// ImportOnboarding writes by jid and never replaces: an admission's history is
// append-only, and a jid already present on the target is a live admission
// this restore must not walk backwards. The present set is READ first,
// because a batch is all-or-nothing and one lost create-if-absent would refuse
// every other row; the write itself stays conditional, so a jid that appears
// in between is a loud refusal. NO gating: that is `apply`
// orchestration in cmd/arizuko.
func ImportOnboarding(ctx context.Context, s *store.Store, rows []OnboardingRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	have, err := readOnboarding(ctx, s)
	if err != nil {
		return 0, err
	}
	seen := make(map[string]bool, len(have)+len(rows))
	for _, r := range have {
		seen[r.JID] = true
	}
	writes := make([]objstore.Write, 0, len(rows))
	for _, r := range rows {
		if seen[r.JID] {
			continue
		}
		seen[r.JID] = true
		w, err := onboardingPut(r)
		if err != nil {
			return 0, fmt.Errorf("insert onboarding %s: %w", r.JID, err)
		}
		w.Cond = objstore.Cond{Item: objstore.ItemAbsent}
		writes = append(writes, w)
	}
	if _, err := s.ApplyInChunks(ctx, "import the admissions", writes); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// CountOnboarding counts every admission row: the proven-empty-target gate's
// third twin, beside CountRouteTokens and CountInvites.
func CountOnboarding(ctx context.Context, s *store.Store) (int, error) {
	rows, err := readOnboarding(ctx, s)
	return len(rows), err
}
