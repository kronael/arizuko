package onboarding

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

func seedFolder(t *testing.T, s *store.Store, folder string) {
	t.Helper()
	if err := groups.PutGroupRow(s, core.Group{Folder: folder}); err != nil {
		t.Fatalf("PutGroup(%q): %v", folder, err)
	}
}

func pendingForTest(t *testing.T, s *store.Store, m core.Message) feeds.PendingMessage {
	t.Helper()
	pending, ok, err := feeds.PendingDelivery(t.Context(), s, m)
	if err != nil || !ok {
		t.Fatalf("pending delivery: %v %v", ok, err)
	}
	return pending
}

type onboardingRace struct {
	objstore.Store
	fire func(context.Context) error
}

func (r *onboardingRace) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if r.fire != nil {
		fire := r.fire
		r.fire = nil
		if err := fire(ctx); err != nil {
			return false, err
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}
