package groups

import (
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
	"testing"
)

// The read names the observer alone, so it is a begins_with over a leading
// fragment of the key. Another observer's subscriptions share the partition and
// must not arrive in it.
func TestWatchedSourcesAnswersOneObserversSubscriptions(t *testing.T) {
	s := storetest.OpenMem(t)
	for _, pair := range [][2]string{{"root", "child"}, {"root", "other"}, {"stranger", "child"}} {
		if err := AddGroupWatcher(s, pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	got := WatchedSources(s, "root")
	if len(got) != 2 {
		t.Fatalf("root watches %v, want two: the read reached another observer's rows or "+
			"missed its own", got)
	}
	if got[0] != "child" || got[1] != "other" {
		t.Errorf("root watches %v, want [child other] in key order", got)
	}
	if only := WatchedSources(s, "stranger"); len(only) != 1 || only[0] != "child" {
		t.Errorf("stranger watches %v, want [child]", only)
	}
}

// Subscribing is IDEMPOTENT and not a claim: no caller reads whether the write
// was the first, and the agent's observe_group tool asks for the subscription to
// exist. A refused create is that state, so it is success.
func TestSubscribingTwiceIsNotAnError(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := AddGroupWatcher(s, "root", "child"); err != nil {
		t.Fatal(err)
	}
	if err := AddGroupWatcher(s, "root", "child"); err != nil {
		t.Fatalf("a repeated subscription errored: %v", err)
	}
	if got := WatchedSources(s, "root"); len(got) != 1 {
		t.Fatalf("root watches %v, want one item", got)
	}
	// Cancelling one that is not there is the same shape from the other side.
	if err := RemoveGroupWatcher(s, "root", "never"); err != nil {
		t.Fatalf("cancelling an absent subscription errored: %v", err)
	}
}

// The coordinate joins two folders on one byte, so a folder carrying that byte
// would split the key somewhere the read never puts it back together.
func TestAWatcherCoordinateCarryingTheSeparatorIsRefused(t *testing.T) {
	s := storetest.OpenMem(t)
	if err := AddGroupWatcher(s, "root"+schema.KeySep+"x", "child"); err == nil {
		t.Error("an observer carrying the coordinate separator was accepted")
	}
	if err := AddGroupWatcher(s, "root", "child"+schema.KeySep+"y"); err == nil {
		t.Error("a source carrying the coordinate separator was accepted")
	}
	if n := storetest.CountItems(t, s, schema.GroupWatchers, schema.OwnerRoutd); n != 0 {
		t.Fatalf("%d items landed; a refused coordinate wrote one anyway", n)
	}
}
