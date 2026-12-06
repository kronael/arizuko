package onboarding

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

func MigrateOnboardingIndexes(ctx context.Context, s *store.Store) error {
	return objstore.Reindex(ctx, s.Obj(), "onboarding-v1", []objstore.Query{{Entity: schema.Onboarding, Partition: schema.OwnerOnbod}, {Entity: schema.OnboardingGates, Partition: schema.OwnerOnbod}, {Entity: schema.OnboardingWork, Partition: schema.OwnerOnbod}})
}

func indexedOnboarding(ctx context.Context, s *store.Store, partition string) ([]OnboardingRow, error) {
	items, err := objstore.IndexItems(ctx, s.Obj(), partition, objstore.KeyPredicate{}, 0)
	if err != nil {
		return nil, err
	}
	out := make([]OnboardingRow, 0, len(items))
	for _, it := range items {
		out = append(out, onboardingFrom(it))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].JID < out[j].JID })
	return out, nil
}

func AwaitingSender(ctx context.Context, s *store.Store, sender string) ([]OnboardingRow, error) {
	return indexedOnboarding(ctx, s, schema.IndexPartition("onboarding/sender", sender))
}

func DueAdmissionGates(ctx context.Context, s *store.Store, now time.Time) ([]objstore.Item, error) {
	return objstore.IndexItems(ctx, s.Obj(), "onboarding/gates/due", objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 0)
}

// AdmitGate reads one gate's quota and commits against the same owner version.
// A refused batch leaves its durable work pending for the next pass.
func AdmitGate(ctx context.Context, s *store.Store, work objstore.Item, now time.Time) ([]string, error) {
	var gate OnboardingGate
	var exists bool
	var ids []string
	next := time.Time{}
	version, err := objstore.ReadConsistent(ctx, s.Obj(), schema.OwnerScope(schema.OwnerOnbod), func(context.Context) error {
		var err error
		ids, next = nil, time.Time{}
		gate, exists, err = Gate(s, work.Key.Sort)
		if err != nil || !exists || !gate.Enabled {
			return err
		}
		queued, err := s.Obj().Query(ctx, objstore.Query{Entity: objstore.IndexEntity, Partition: schema.IndexPartition("onboarding/queue", gate.Gate), Limit: 1})
		if err != nil || len(queued) == 0 {
			return err
		}
		day := now.UTC().Truncate(24 * time.Hour)
		admitted, err := AdmittedInWindow(s, gate.Gate, schema.OnbodTS(day), schema.OnbodTS(day.Add(24*time.Hour)))
		if err != nil {
			return err
		}
		if admitted >= gate.LimitPerDay {
			next = day.Add(24 * time.Hour)
			return nil
		}
		ids, err = QueuedJIDs(s, gate.Gate, min(gate.LimitPerDay-admitted, objstore.IndexBatchSize))
		return err
	})
	if err != nil {
		return nil, err
	}
	var writes []objstore.Write
	for _, jid := range ids {
		key, err := onboardingKey(jid)
		if err != nil {
			return nil, err
		}
		writes = append(writes, objstore.Write{Op: objstore.Update, Entity: schema.Onboarding, Key: key,
			Attrs: map[string]string{schema.AttrOnbStatus: schema.StatusApproved, schema.AttrOnbAdmittedAt: schema.OnbodTS(now)},
			Cond:  objstore.Cond{Where: []objstore.Cmp{{Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: schema.StatusQueued}, {Attr: schema.AttrOnbGate, Op: objstore.Eq, Value: gate.Gate}}}})
	}
	if len(writes) == 0 {
		write := objstore.Write{Op: objstore.Delete, Entity: schema.OnboardingWork, Key: work.Key,
			Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{{Attr: "generation", Op: objstore.Eq, Value: work.Attrs["generation"]}}}}
		if !next.IsZero() {
			write.Op, write.Attrs = objstore.Update, map[string]string{"due": core.TS(next)}
		}
		writes = append(writes, write)
	}
	var ok bool
	if len(ids) == 0 {
		ok, err = s.TryWriteEntities(ctx, nil, writes...)
	} else {
		ok, err = s.TryWriteOwnerEntitiesAt(ctx, schema.OwnerOnbod, version, writes)
	}
	if err != nil || !ok {
		return nil, err
	}
	return ids, nil
}

func PairingWork(ctx context.Context, s *store.Store) ([]objstore.Item, error) {
	return objstore.IndexItems(ctx, s.Obj(), "onboarding/pairings", objstore.KeyPredicate{}, 0)
}

func AcknowledgePairing(ctx context.Context, s *store.Store, work objstore.Item) error {
	// A refused acknowledgement leaves a replacement edge pending.
	_, err := s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.ACLMembership, Key: work.Key,
		Attrs: map[string]string{"_onboarding_ack": schema.FlagSet}, Cond: objstore.Cond{Item: objstore.ItemPresent, Where: []objstore.Cmp{
			{Attr: objstore.IndexRevision, Op: objstore.Eq, Value: work.Attrs[objstore.IndexRevision]},
			{Attr: schema.AttrMemAddedBy, Op: objstore.Eq, Value: schema.PairingAddedBy},
		}}})
	return err
}

func PairingWorkIdentity(work objstore.Item) (string, string, error) {
	child, parent, err := acl.MembershipEdgeOf(work)
	if err != nil {
		return "", "", fmt.Errorf("pairing work: %w", err)
	}
	return child, parent, nil
}

func ReadyOnboardingPrompts(ctx context.Context, s *store.Store, now time.Time) ([]OnboardingRow, error) {
	items, err := objstore.IndexItems(ctx, s.Obj(), "onboarding/prompts", objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 0)
	if err != nil {
		return nil, err
	}
	rows := make([]OnboardingRow, 0, len(items))
	for _, it := range items {
		rows = append(rows, onboardingFrom(it))
	}
	return rows, nil
}

func OnboardingPrompt(ctx context.Context, s *store.Store, jid string) (id string, at time.Time, err error) {
	key, err := onboardingKey(jid)
	if err != nil {
		return "", at, err
	}
	it, exists, err := s.ItemAt(ctx, schema.Onboarding, key)
	if err != nil || !exists {
		return "", at, err
	}
	id = it.Attrs["_prompt_id"]
	if id == "" || it.Attrs["_prompt_queued"] != "" || it.Attrs[schema.AttrOnbStatus] != schema.StatusAwaitingMessage || it.Attrs[schema.AttrOnbUserSub] != "" {
		return "", at, nil
	}
	at, err = time.Parse(time.RFC3339, it.Attrs[schema.AttrOnbPromptedAt])
	return id, at, err
}

func CompleteOnboardingPrompt(ctx context.Context, s *store.Store, jid, id string, queued bool) error {
	return completeOnboardingOutput(ctx, s, jid, "prompt", id, schema.StatusAwaitingMessage, queued)
}

func ReadyOnboardingNotices(ctx context.Context, s *store.Store, now time.Time) ([]objstore.Item, error) {
	items, err := objstore.IndexItems(ctx, s.Obj(), "onboarding/notices", objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(now) + "\x7f"}, 0)
	return slices.DeleteFunc(items, func(it objstore.Item) bool {
		return it.Attrs["_notice_queued"] != "" || it.Attrs["_notice_id"] == "" || it.Attrs["_notice_state"] != it.Attrs[schema.AttrOnbStatus] || it.Attrs["_notice_retry_at"] > core.TS(now)
	}), err
}

func CompleteOnboardingNotice(ctx context.Context, s *store.Store, work objstore.Item, queued bool) error {
	return completeOnboardingOutput(ctx, s, work.Key.Sort, "notice", work.Attrs["_notice_id"], work.Attrs["_notice_state"], queued)
}

func completeOnboardingOutput(ctx context.Context, s *store.Store, jid, kind, id, status string, queued bool) error {
	key, err := onboardingKey(jid)
	if err != nil {
		return err
	}
	prefix := "_" + kind
	attrs := map[string]string{prefix + "_retry_at": core.TS(time.Now().Add(30 * time.Second))}
	if queued {
		attrs = map[string]string{prefix + "_queued": schema.FlagSet}
	}
	// A refused acknowledgement belongs to a superseded generation.
	_, err = s.TryWriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.Onboarding, Key: key, Attrs: attrs,
		Cond: objstore.Cond{Where: []objstore.Cmp{{Attr: prefix + "_id", Op: objstore.Eq, Value: id}, {Attr: schema.AttrOnbStatus, Op: objstore.Eq, Value: status}}}})
	return err
}

// QueuePairingGreeting commits the credential hash and its single outbound
// message together. Repeating a generation does not mint another credential.
func QueuePairingGreeting(ctx context.Context, s *store.Store, id, jid, sender string, at time.Time, base, greeting string) error {
	if _, exists, err := messages.MessageAt(ctx, s, jid, id); err != nil || exists {
		return err
	}
	token, credential, err := pairingMint(sender, "")
	if err != nil {
		return err
	}
	minted, err := time.Parse(time.RFC3339Nano, credential.Attrs[routes.AttrTokCreatedAt])
	if err != nil {
		return err
	}
	content := "Set up your account: " + strings.TrimRight(base, "/") + "/pair/" + token
	if greeting != "" {
		content = greeting + "\n" + content
	}
	m := core.Message{ID: id, ChatJID: jid, Timestamp: at, Sender: messages.SystemSender, BotMsg: true, Content: content}
	_, err = messages.AppendMessageWith(ctx, s, m, core.MessageStatusPending, messages.MessageOptions{Exact: true,
		Delivery: map[string]string{"next_attempt_at": core.NowTS(), "expires_at": core.TS(minted.Add(PairingTTL))}, Also: []objstore.Write{credential}})
	if err != nil {
		return err
	}
	_, exists, err := messages.MessageAt(ctx, s, jid, id)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("pairing greeting %s was not queued", id)
	}
	return nil
}
