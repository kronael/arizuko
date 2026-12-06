package onboarding

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

type onboardingNoticeRace struct {
	objstore.Store
	approve func() error
}

func (r *onboardingNoticeRace) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == schema.Onboarding && q.Key.Op == objstore.ExactKey && r.approve != nil {
		approve := r.approve
		r.approve = nil
		if err := approve(); err != nil {
			return nil, err
		}
	}
	return r.Store.Query(ctx, q)
}

func TestOnboardingNoticeSkipsConcurrentApproval(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	queueAdmission(t, s, "chat", "*")
	r := store.NewOver(&onboardingNoticeRace{Store: raw, approve: func() error { return ApproveOnboarding(s, "chat") }})
	if work, err := ReadyOnboardingNotices(t.Context(), r, time.Now().Add(time.Second)); err != nil || len(work) != 0 {
		t.Fatalf("stale notice: %v %v", work, err)
	}
}

func TestOnboardingArchiveKeepsWork(t *testing.T) {
	s, dst := storetest.OpenMem(t), storetest.OpenMem(t)
	queueAdmission(t, s, "notice", "*")
	if _, err := InsertOnboarding(s, "prompt", "sender"); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOnboardingPrompt(s, "prompt"); err != nil {
		t.Fatal(err)
	}
	id, _, err := OnboardingPrompt(t.Context(), s, "prompt")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := ExportOnboarding(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ImportOnboarding(t.Context(), dst, rows); err != nil {
		t.Fatal(err)
	}
	if got, _, err := OnboardingPrompt(t.Context(), dst, "prompt"); err != nil || got != id {
		t.Fatalf("greeting lost: %q %v", got, err)
	}
	if notices, err := ReadyOnboardingNotices(t.Context(), dst, time.Now().Add(time.Second)); err != nil || len(notices) != 1 {
		t.Fatalf("notice lost: %v %v", notices, err)
	}
}

func TestOnboardingArchiveKeepsCredentialExpiry(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			s, dst := storetest.OpenMem(t), storetest.OpenMem(t)
			now := time.Now()
			if err := QueuePairingGreeting(t.Context(), s, "pair", "chat", "sender", now, "https://example.com", ""); err != nil {
				t.Fatal(err)
			}
			work, err := feeds.PendingOutbound(t.Context(), s, now.Add(time.Second), 1)
			if err != nil || len(work) != 1 {
				t.Fatalf("pending: %v %v", work, err)
			}
			if failed {
				if err := feeds.DeadLetter(t.Context(), s, work[0], 3); err != nil {
					t.Fatal(err)
				}
			}
			var archive bytes.Buffer
			if _, err := messages.ExportMessagesJSONL(t.Context(), s, &archive); err != nil {
				t.Fatal(err)
			}
			if _, _, bad, err := messages.ImportMessagesJSONL(t.Context(), dst, &archive, 1); err != nil || len(bad) != 0 {
				t.Fatalf("restore: %v %v", bad, err)
			}
			var restored []feeds.PendingMessage
			if failed {
				restored, err = feeds.DeadLetters(t.Context(), dst, "", 10)
			} else {
				restored, err = feeds.PendingOutbound(t.Context(), dst, now.Add(time.Second), 10)
			}
			if err != nil || len(restored) != 1 || !restored[0].ExpiresAt.Equal(work[0].ExpiresAt) {
				t.Fatalf("expiry lost: %v %v", restored, err)
			}
		})
	}
}

func TestOnboardingDeliveryKeepsConcurrentMetadata(t *testing.T) {
	for _, replay := range []bool{false, true} {
		t.Run(fmt.Sprint(replay), func(t *testing.T) {
			s, raw := storetest.OpenRaw(t)
			if err := QueuePairingGreeting(t.Context(), s, "pair", "chat", "sender", time.Now(), "https://example.com", ""); err != nil {
				t.Fatal(err)
			}
			m, ok := messages.MessageByID(s, "chat", "pair")
			if !ok {
				t.Fatal("message missing")
			}
			status := core.MessageStatusPending
			if replay {
				if err := feeds.DeadLetter(t.Context(), s, pendingForTest(t, s, m), 1); err != nil {
					t.Fatal(err)
				}
				status = core.MessageStatusFailed
			}
			key, err := feeds.DeliveryMessageKey(t.Context(), s, m)
			if err != nil {
				t.Fatal(err)
			}
			source := messages.DeliveryKey(status, key)
			expiry := core.TS(time.Now().Add(-time.Second))
			r := store.NewOver(&onboardingRace{Store: raw, fire: func(ctx context.Context) error {
				return s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Update, Entity: schema.MessageDelivery, Key: source, Attrs: map[string]string{"expires_at": expiry}})
			}})
			if replay {
				if ok, err := feeds.ReplayDeadLetter(t.Context(), r, m); err != nil || ok {
					t.Fatalf("stale replay: %v %v", ok, err)
				}
			} else if err := feeds.DeadLetter(t.Context(), r, pendingForTest(t, s, m), 1); err != nil {
				t.Fatal(err)
			}
			after, exists, err := s.ItemAt(t.Context(), schema.MessageDelivery, source)
			if err != nil || !exists || after.Attrs["expires_at"] != expiry {
				t.Fatalf("new metadata lost: %v %v %v", after, exists, err)
			}
		})
	}
}

func TestOnboardingReadsOnlyDueWork(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	now := time.Now()
	var rows []OnboardingRow
	for i := range 40 {
		rows = append(rows, OnboardingRow{JID: fmt.Sprint(i), Sender: fmt.Sprint(i), Status: schema.StatusAwaitingMessage, Created: schema.OnbodTS(now), PromptedAt: schema.OnbodTS(now)})
	}
	if _, err := ImportOnboarding(t.Context(), s, rows); err != nil {
		t.Fatal(err)
	}
	if _, err := InsertOnboarding(s, "ready", "sender"); err != nil {
		t.Fatal(err)
	}
	c := &storetest.ReadCounter{Store: raw}
	reader := store.NewOver(c)
	ready, err := ReadyOnboardingPrompts(t.Context(), reader, now.Add(time.Second))
	if err != nil || len(ready) != 1 || ready[0].JID != "ready" || c.Rows != 2 {
		t.Fatalf("ready=%v err=%v rows=%d", ready, err, c.Rows)
	}
	if _, err := ClaimOnboardingPrompt(s, "ready"); err != nil {
		t.Fatal(err)
	}
	id, _, err := OnboardingPrompt(t.Context(), s, "ready")
	if err != nil || id == "" {
		t.Fatalf("generation: %q %v", id, err)
	}
	if err := CompleteOnboardingPrompt(t.Context(), s, "ready", id, true); err != nil {
		t.Fatal(err)
	}
	c.Rows = 0
	if ready, err := ReadyOnboardingPrompts(t.Context(), reader, now.Add(time.Hour)); err != nil || len(ready) != 0 || c.Rows != 0 {
		t.Fatalf("acked prompts: %v %v rows=%d", ready, err, c.Rows)
	}
	c.Rows = 0
	awaiting, err := AwaitingSender(t.Context(), reader, "sender")
	if err != nil || len(awaiting) != 1 || c.Rows != 2 {
		t.Fatalf("sender: %v %v rows=%d", awaiting, err, c.Rows)
	}
}

func TestOnboardingGreetingGenerationAndAtomicQueue(t *testing.T) {
	s := storetest.OpenMem(t)
	if _, err := InsertOnboarding(s, "chat", "sender"); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOnboardingPrompt(s, "chat"); err != nil {
		t.Fatal(err)
	}
	id, at, err := OnboardingPrompt(t.Context(), s, "chat")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := QueuePairingGreeting(t.Context(), s, id, "chat", "sender", at, "https://example.com", "Hello"); err != nil {
			t.Fatal(err)
		}
	}
	messages, err := messages.MessagesSince(s, "chat", time.Time{})
	if err != nil || len(messages) != 1 {
		t.Fatalf("greetings: %v %v", messages, err)
	}
	token := strings.Split(messages[0].Content, "/pair/")[1]
	if sender, err := PeekPairing(s, token); err != nil || sender != "sender" {
		t.Fatalf("credential: %s %v", sender, err)
	}
	tokens, err := s.Obj().Query(t.Context(), objstore.Query{Entity: schema.RouteTokens, Partition: schema.OwnerRoutd})
	if err != nil || len(tokens) != 1 {
		t.Fatalf("credentials: %d %v", len(tokens), err)
	}
	pending, ok, err := feeds.PendingDelivery(t.Context(), s, messages[0])
	if err != nil || !ok || pending.ExpiresAt.IsZero() {
		t.Fatalf("pending greeting: %v %v %v", pending, ok, err)
	}
	if err := RepromptOnboarding(s, "chat"); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaimOnboardingPrompt(s, "chat"); err != nil {
		t.Fatal(err)
	}
	next, _, err := OnboardingPrompt(t.Context(), s, "chat")
	if err != nil || next == id {
		t.Fatalf("next generation: %s %v", next, err)
	}
	if err := CompleteOnboardingPrompt(t.Context(), s, "chat", id, true); err != nil {
		t.Fatal(err)
	}
	ready, err := ReadyOnboardingPrompts(t.Context(), s, time.Now().Add(time.Second))
	if err != nil || len(ready) != 1 {
		t.Fatalf("old ack consumed new greeting: %v %v", ready, err)
	}
}

func queueAdmission(t *testing.T, s *store.Store, jid, gate string) {
	t.Helper()
	if _, err := InsertOnboarding(s, jid, jid); err != nil {
		t.Fatal(err)
	}
	if err := QueueOnboarding(s, jid, "user:"+jid, gate); err != nil {
		t.Fatal(err)
	}
}
func oneGateWork(t *testing.T, s *store.Store, now time.Time) objstore.Item {
	t.Helper()
	work, err := DueAdmissionGates(t.Context(), s, now)
	if err != nil || len(work) != 1 {
		t.Fatalf("gate work: %v %v", work, err)
	}
	return work[0]
}
func runGate(t *testing.T, s *store.Store, now time.Time, want string) {
	t.Helper()
	ids, err := AdmitGate(t.Context(), s, oneGateWork(t, s, now), now)
	if err != nil || strings.Join(ids, ",") != want {
		t.Fatalf("admitted %v, want %q: %v", ids, want, err)
	}
}

func TestOnboardingGateTransitionsAndQuotaKeys(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	now := time.Now().UTC()
	if err := PutGate(s, "*", 1); err != nil {
		t.Fatal(err)
	}
	var old []OnboardingRow
	for i := range 40 {
		old = append(old, OnboardingRow{JID: fmt.Sprint(i), Sender: fmt.Sprint(i), Status: schema.StatusApproved, Gate: "*", Created: schema.OnbodTS(now.Add(-48 * time.Hour)), AdmittedAt: schema.OnbodTS(now.Add(-48 * time.Hour))})
	}
	if _, err := ImportOnboarding(t.Context(), s, old); err != nil {
		t.Fatal(err)
	}
	c := &storetest.ReadCounter{Store: raw}
	r := store.NewOver(c)
	day := now.Truncate(24 * time.Hour)
	if n, err := AdmittedInWindow(r, "*", schema.OnbodTS(day), schema.OnbodTS(day.Add(24*time.Hour))); err != nil || n != 0 || c.Rows != 0 {
		t.Fatalf("quota read historical rows: %d %v rows=%d", n, err, c.Rows)
	}
	queueAdmission(t, s, "first", "*")
	queueAdmission(t, s, "second", "*")
	runGate(t, s, now, "first")
	runGate(t, s, now, "")
	if due, err := DueAdmissionGates(t.Context(), s, now); err != nil || len(due) != 0 {
		t.Fatalf("quota not deferred: %v %v", due, err)
	}
	if err := DenyOnboarding(s, "first"); err != nil {
		t.Fatal(err)
	}
	runGate(t, s, now, "second")
	queueAdmission(t, s, "third", "*")
	runGate(t, s, now, "")
	if err := PutGate(s, "*", 2); err != nil {
		t.Fatal(err)
	}
	runGate(t, s, now, "third")
	queueAdmission(t, s, "fourth", "*")
	runGate(t, s, now, "")
	runGate(t, s, day.Add(24*time.Hour), "fourth")
}

func TestOnboardingQuotaKeepsConcurrentApproval(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	if err := PutGate(s, "*", 1); err != nil {
		t.Fatal(err)
	}
	queueAdmission(t, s, "candidate", "*")
	queueAdmission(t, s, "other", "*")
	work := oneGateWork(t, s, time.Now())
	raced := store.NewOver(&onboardingRace{Store: raw, fire: func(context.Context) error { return ApproveOnboarding(s, "other") }})
	ids, err := AdmitGate(t.Context(), raced, work, time.Now())
	if err != nil || len(ids) != 0 || admissionItem(t, s, "candidate").Attrs[schema.AttrOnbStatus] != schema.StatusQueued {
		t.Fatalf("quota race admitted %v: %v", ids, err)
	}
}

func TestPairingAcknowledgementKeepsNewEdge(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	if err := acl.AddMembership(s, "sender", "user", schema.PairingAddedBy); err != nil {
		t.Fatal(err)
	}
	work, err := PairingWork(t.Context(), s)
	if err != nil || len(work) != 1 {
		t.Fatalf("pairing: %v %v", work, err)
	}
	key, _ := acl.MembershipKey("sender", "user")
	if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Delete, Entity: schema.ACLMembership, Key: key}); err != nil {
		t.Fatal(err)
	}
	if err := acl.AddMembership(s, "sender", "user", schema.PairingAddedBy); err != nil {
		t.Fatal(err)
	}
	if err := AcknowledgePairing(t.Context(), s, work[0]); err != nil {
		t.Fatal(err)
	}
	fresh, err := PairingWork(t.Context(), s)
	if err != nil || len(fresh) != 1 {
		t.Fatalf("old ack consumed new pairing: %v %v", fresh, err)
	}
	if err := AcknowledgePairing(t.Context(), s, fresh[0]); err != nil {
		t.Fatal(err)
	}
	c := &storetest.ReadCounter{Store: raw}
	if work, err := PairingWork(t.Context(), store.NewOver(c)); err != nil || len(work) != 0 || c.Rows != 0 {
		t.Fatalf("acked pairing: %v %v rows=%d", work, err, c.Rows)
	}
}

func TestExpiredCredentialCannotBeReplayed(t *testing.T) {
	s := storetest.OpenMem(t)
	m := core.Message{ID: "expired", ChatJID: "chat", Timestamp: time.Now().Add(-time.Hour), BotMsg: true}
	if _, err := messages.AppendMessageWith(t.Context(), s, m, core.MessageStatusPending, messages.MessageOptions{Exact: true, Delivery: map[string]string{"expires_at": core.TS(time.Now().Add(-time.Minute)), "next_attempt_at": core.TS(time.Now().Add(time.Hour))}}); err != nil {
		t.Fatal(err)
	}
	due, err := feeds.PendingOutbound(t.Context(), s, time.Now(), 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("expiry not due: %v %v", due, err)
	}
	if err := feeds.DeadLetter(t.Context(), s, due[0], 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := feeds.ReplayDeadLetter(t.Context(), s, m); err == nil || ok {
		t.Fatalf("expired replay: %v %v", ok, err)
	}
}

func TestOnboardingWorkMigrationRunsOnce(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	now := time.Now()
	primary, err := onboardingPut(OnboardingRow{JID: "legacy", Sender: "sender", Status: schema.StatusQueued, Gate: "*", Created: schema.OnbodTS(now), QueuedAt: schema.OnbodTS(now)})
	if err != nil {
		t.Fatal(err)
	}
	gate, err := gateUpsert("*", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := raw.GuardedBatch(t.Context(), nil, []objstore.Write{primary, gate}); err != nil || !ok {
		t.Fatalf("legacy: %v %v", ok, err)
	}
	if err := MigrateOnboardingIndexes(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	runGate(t, s, now, "legacy")
	c := &storetest.ReadCounter{Store: raw}
	if err := MigrateOnboardingIndexes(t.Context(), store.NewOver(c)); err != nil || c.Rows != 1 {
		t.Fatalf("repeat migration %v rows=%d", err, c.Rows)
	}
}

func TestOnboardingGateAcknowledgementKeepsQuotaRelease(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	now := time.Now()
	if err := PutGate(s, "*", 1); err != nil {
		t.Fatal(err)
	}
	queueAdmission(t, s, "first", "*")
	queueAdmission(t, s, "second", "*")
	runGate(t, s, now, "first")
	work := oneGateWork(t, s, now)
	raced := store.NewOver(&onboardingRace{Store: raw, fire: func(context.Context) error { return DenyOnboarding(s, "first") }})
	if ids, err := AdmitGate(t.Context(), raced, work, now); err != nil || len(ids) != 0 {
		t.Fatalf("old quota pass: %v %v", ids, err)
	}
	runGate(t, s, now, "second")
}

func TestOnboardingAdmissionKeepsChangedRow(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	if err := PutGate(s, "*", 1); err != nil {
		t.Fatal(err)
	}
	queueAdmission(t, s, "candidate", "*")
	work := oneGateWork(t, s, time.Now())
	raced := store.NewOver(&onboardingRace{Store: raw, fire: func(ctx context.Context) error {
		// Change only the row, independently exercising its state guard.
		_, err := s.Obj().GuardedBatch(ctx, nil, []objstore.Write{{Op: objstore.Update, Entity: schema.Onboarding, Key: objstore.Key{Partition: schema.OwnerOnbod, Sort: "candidate"}, Attrs: map[string]string{schema.AttrOnbStatus: statusRefused}}})
		return err
	}})
	if ids, err := AdmitGate(t.Context(), raced, work, time.Now()); err != nil || len(ids) != 0 {
		t.Fatalf("changed row admitted: %v %v", ids, err)
	}
	if state := admissionItem(t, s, "candidate").Attrs[schema.AttrOnbStatus]; state != statusRefused {
		t.Fatalf("operator state overwritten: %s", state)
	}
}

func TestOnboardingVerdictKeepsResolvedData(t *testing.T) {
	for _, paired := range []bool{false, true} {
		t.Run(fmt.Sprint(paired), func(t *testing.T) {
			s := storetest.OpenMem(t)
			if _, err := InsertOnboarding(s, "chat", "sender"); err != nil {
				t.Fatal(err)
			}
			if paired {
				setAdmission(t, s, "chat", map[string]string{schema.AttrOnbUserSub: "original"})
			} else {
				setAdmission(t, s, "chat", map[string]string{schema.AttrOnbStatus: statusRefused})
			}
			if err := QueueOnboarding(s, "chat", "replacement", "*"); err != nil {
				t.Fatal(err)
			}
			after := admissionItem(t, s, "chat")
			if paired && after.Attrs[schema.AttrOnbUserSub] != "original" || !paired && after.Attrs[schema.AttrOnbStatus] != statusRefused {
				t.Fatalf("resolved data overwritten: %v", after.Attrs)
			}
		})
	}
}

func TestOnboardingNoticeRetainsGenerationAndCancelsOnAdmission(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	queueAdmission(t, s, "chat", "*")
	first, err := ReadyOnboardingNotices(t.Context(), s, time.Now().Add(time.Second))
	if err != nil || len(first) != 1 {
		t.Fatalf("notice: %v %v", first, err)
	}
	if err := RepromptOnboarding(s, "chat"); err != nil {
		t.Fatal(err)
	}
	if err := QueueOnboarding(s, "chat", "user", "*"); err != nil {
		t.Fatal(err)
	}
	if err := CompleteOnboardingNotice(t.Context(), s, first[0], true); err != nil {
		t.Fatal(err)
	}
	next, err := ReadyOnboardingNotices(t.Context(), s, time.Now().Add(time.Second))
	if err != nil || len(next) != 1 || next[0].Attrs["_notice_id"] == first[0].Attrs["_notice_id"] {
		t.Fatalf("notice generation lost: %v %v", next, err)
	}
	if err := ApproveOnboarding(s, "chat"); err != nil {
		t.Fatal(err)
	}
	c := &storetest.ReadCounter{Store: raw}
	if work, err := ReadyOnboardingNotices(t.Context(), store.NewOver(c), time.Now().Add(time.Hour)); err != nil || len(work) != 0 || c.Rows != 0 {
		t.Fatalf("obsolete notice: %v %v rows=%d", work, err, c.Rows)
	}
}
