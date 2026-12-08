// Package testutil provides runed test fixtures.
package testutil

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/runed"
	runedv1 "github.com/kronael/arizuko/runed/api/v1"
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

func Open(t testing.TB) *runed.DB {
	t.Helper()
	h, release, err := store.TestOwner(schema.OwnerRuned, runstore.Entities...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})
	return runed.OpenOver(h)
}

type FakeRuntime struct {
	Fn func(context.Context, runed.Turn) runed.RunResult
}

func (f FakeRuntime) Run(ctx context.Context, turn runed.Turn) runed.RunResult {
	if f.Fn == nil {
		return runed.RunResult{Outcome: runedv1.OutcomeSilent}
	}
	return f.Fn(ctx, turn)
}
func (FakeRuntime) Kill(string) error { return nil }
