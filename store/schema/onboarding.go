package schema

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
)

const OnbodTSWidth = 20

func OnbodTS(at time.Time) string { return at.UTC().Format(time.RFC3339) }

const (
	AttrOnbStatus     = "status"
	AttrOnbSender     = "sender"
	AttrOnbUserSub    = "user_sub"
	AttrOnbGate       = "gate"
	AttrOnbCreated    = "created"
	AttrOnbPromptedAt = "prompted_at"
	AttrOnbQueuedAt   = "queued_at"
	AttrOnbAdmittedAt = "admitted_at"
)

const (
	AttrGateLimitPerDay = "limit_per_day"
	AttrGateEnabled     = "enabled"
)

const (
	StatusAwaitingMessage = "awaiting_message"
	StatusQueued          = "queued"
	StatusApproved        = "approved"
)

func IntAttr(entity string, it objstore.Item, attr string) (int, error) {
	text, ok := it.Attrs[attr]
	if !ok {
		return 0, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("%s %q: %s is %q, which is not a number: %w",
			entity, it.Key.Sort, attr, text, err)
	}
	return n, nil
}

func onboardingIndexes(it objstore.Item) []objstore.Key {
	a := it.Attrs
	var keys []objstore.Key
	add := func(kind string, order string, values ...string) {
		keys = append(keys, objstore.DueIndexKey(IndexPartition("onboarding/"+kind, values...), order, Onboarding, it.Key))
	}
	if a["_notice_id"] != "" && a["_notice_queued"] == "" && a["_notice_state"] == a[AttrOnbStatus] {
		keys = append(keys, objstore.DueIndexKey("onboarding/notices", a["_notice_retry_at"], Onboarding, it.Key))
	}
	switch a[AttrOnbStatus] {
	case StatusAwaitingMessage:
		if a[AttrOnbUserSub] != "" || a[AttrOnbSender] == "" {
			break
		}
		add("sender", "", a[AttrOnbSender])
		if a[AttrOnbPromptedAt] == "" || a["_prompt_id"] != "" && a["_prompt_queued"] == "" {
			due := a["_prompt_retry_at"]
			if due == "" {
				due = core.TS(time.Time{})
			}
			keys = append(keys, objstore.DueIndexKey("onboarding/prompts", due, Onboarding, it.Key))
		}
	case StatusQueued:
		add("queue", a[AttrOnbQueuedAt], a[AttrOnbGate])
		add("queued_user", "", a[AttrOnbUserSub])
	case StatusApproved:
		add("approved_user", "", a[AttrOnbUserSub])
		if a[AttrOnbUserSub] == "" && a[AttrOnbSender] != "" {
			add("sender", "", a[AttrOnbSender])
		}
		if at := a[AttrOnbAdmittedAt]; at != "" && a[AttrOnbGate] != "" {
			add("admitted", at, a[AttrOnbGate], strings.SplitN(at, "T", 2)[0])
		}
	}
	return keys
}

func onboardingCompanions(entity string, before, after objstore.Item) []objstore.Write {
	var gates []string
	switch entity {
	case OnboardingGates:
		if before.Attrs[objstore.IndexRevision] != "" && before.Key == after.Key && before.Attrs[AttrGateEnabled] == after.Attrs[AttrGateEnabled] && before.Attrs[AttrGateLimitPerDay] == after.Attrs[AttrGateLimitPerDay] {
			return nil
		}
		gates = []string{before.Key.Sort, after.Key.Sort}
	case Onboarding:
		changed := before.Attrs[objstore.IndexRevision] == ""
		for _, field := range []string{AttrOnbStatus, AttrOnbGate, AttrOnbQueuedAt, AttrOnbAdmittedAt} {
			changed = changed || before.Attrs[field] != after.Attrs[field]
		}
		if !changed {
			return nil
		}
		for _, it := range []objstore.Item{before, after} {
			if it.Attrs[AttrOnbStatus] == StatusQueued || it.Attrs[AttrOnbStatus] == StatusApproved {
				gates = append(gates, it.Attrs[AttrOnbGate])
			}
		}
	}
	slices.Sort(gates)
	var writes []objstore.Write
	for _, gate := range slices.Compact(gates) {
		if gate != "" {
			writes = append(writes, objstore.Write{Op: objstore.Merge, Entity: OnboardingWork,
				Key: objstore.Key{Partition: OwnerOnbod, Sort: gate}, Attrs: map[string]string{"generation": rand.Text(), "due": core.TS(time.Time{})}})
		}
	}
	return writes
}

// PairingAddedBy stamps acl_membership.added_by on every edge pairing writes.
// Unpair is scoped to it so it can never reach role membership.
const PairingAddedBy = "pairing"
