package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// groupsRefused is a store whose batch fails when it creates a group.
type groupsRefused struct{ objstore.Store }

func (s groupsRefused) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if w.Entity == schema.Groups {
			return false, errors.New("store down")
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

// A world write that fails before the groups row commits leaves the invite
// usable: the same person retries with the same redemption.
func TestFailedWorldWriteKeepsTheInvite(t *testing.T) {
	db := testDB(t)
	seedRedemption(t, db, "github:bob", "/")
	t.Setenv("DATA_DIR", t.TempDir())

	w := postCreateWorld(store.NewOver(groupsRefused{db.Obj()}), "github:bob", "bobsworld", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("failed write: %d %s", w.Code, w.Body.String())
	}
	if n := redemptionCount(t, db, "github:bob"); n != 1 {
		t.Fatalf("redemptions after a failed write = %d, want 1", n)
	}
	if w := postCreateWorld(db, "github:bob", "bobsworld", ""); w.Code != http.StatusSeeOther {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	if n := redemptionCount(t, db, "github:bob"); n != 0 {
		t.Errorf("redemptions after the world exists = %d, want 0", n)
	}
}

// Once the groups row exists the invite stays spent, and resubmitting the form
// finishes that world.
func TestFailedGroupSetupKeepsTheSpendAndTheRetryFinishes(t *testing.T) {
	db := testDB(t)
	seedRedemption(t, db, "github:bob", "/")
	data := t.TempDir()
	t.Setenv("DATA_DIR", data)
	blocker := filepath.Join(data, "groups", "bobsworld")
	if err := os.MkdirAll(filepath.Dir(blocker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	w := postCreateWorld(db, "github:bob", "bobsworld", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("failed setup: %d %s", w.Code, w.Body.String())
	}
	if n := redemptionCount(t, db, "github:bob"); n != 0 {
		t.Fatalf("redemptions with the world row present = %d, want 0", n)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if w := postCreateWorld(db, "github:bob", "bobsworld", ""); w.Code != http.StatusSeeOther {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	if fi, err := os.Stat(blocker); err != nil || !fi.IsDir() {
		t.Errorf("the retry did not set the group directory up: %v", err)
	}
}
