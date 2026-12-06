package chats

import (
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/storetest"
	"testing"
	"time"
)

// ROUTING.md — engagement primitives.
func TestEngagement_SetAndCheck(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	now := time.Now()
	if engagedNow(s, "jid1", "") {
		t.Fatal("missing row should be idle")
	}
	if err := BumpEngagement(s, "jid1", "", "folderA", now.Add(10*time.Minute)); err != nil {
		t.Fatalf("SetEngagement: %v", err)
	}
	if !engagedNow(s, "jid1", "") {
		t.Fatal("expected engaged after SetEngagement")
	}
	if err := BumpEngagement(s, "jid1", "", "folderA", time.Time{}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected idle after clear")
	}
	if err := BumpEngagement(s, "jid1", "", "folderA", now.Add(-time.Second)); err != nil {
		t.Fatalf("past: %v", err)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected idle for past deadline")
	}
}

// SetLastReply preserves last_reply_id on empty replyID and records the
// folder in engaged_folder. BumpEngagement toggles engaged_until without
// stomping last_reply_id.
func TestEngagement_SetLastReplyAndBump(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()

	if err := SetLastReply(s, "jid1", "", "rid-1", "folderA"); err != nil {
		t.Fatal(err)
	}
	if err := BumpEngagement(s, "jid1", "", "folderA", now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := LastReplyID(s, "jid1", ""); got != "rid-1" {
		t.Fatalf("last_reply_id = %q", got)
	}
	if !engagedNow(s, "jid1", "") {
		t.Fatal("expected engaged")
	}
	if err := BumpEngagement(s, "jid1", "", "folderA", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := LastReplyID(s, "jid1", ""); got != "rid-1" {
		t.Fatalf("last_reply_id should be preserved, got %q", got)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected cleared")
	}
}

// The window names its folder with no prior reply: BumpEngagement writes both.
// A SetEngagement on a fresh (jid, topic) still surfaces the folder.
func TestEngagement_WindowNamesItsFolder(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	now := time.Now()

	if e, live := ReadEngagement(s, "jid1", ""); live || e.Folder != "" {
		t.Fatalf("empty case = %q, live=%v", e.Folder, live)
	}

	if err := BumpEngagement(s, "jid1", "", "folderA", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if e, live := ReadEngagement(s, "jid1", ""); !live || e.Folder != "folderA" {
		t.Fatalf("engaged folder (no prior reply) = %q live=%v, want folderA", e.Folder, live)
	}
}

// engagedNow reports whether (jid, topic) has a live window.
func engagedNow(s *store.Store, jid, topic string) bool {
	_, live := ReadEngagement(s, jid, topic)
	return live
}
