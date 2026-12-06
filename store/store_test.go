package store

import (
	"testing"
	"time"
)

func TestOpenMem(t *testing.T) {
	s, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
}

func TestSessionState(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	s.SetSession("main", "", "sess-1")
	if got, ok := s.GetSession("main", ""); !ok || got != "sess-1" {
		t.Fatalf("expected sess-1, got %q", got)
	}

	s.DeleteSession("main", "")
	if got, _ := s.GetSession("main", ""); got != "" {
		t.Fatalf("expected empty after delete, got %q", got)
	}
}

// ROUTING.md — engagement primitives.
func TestEngagement_SetAndCheck(t *testing.T) {
	s := openMem(t)
	defer s.Close()

	now := time.Now()
	if engagedNow(s, "jid1", "") {
		t.Fatal("missing row should be idle")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(10*time.Minute)); err != nil {
		t.Fatalf("SetEngagement: %v", err)
	}
	if !engagedNow(s, "jid1", "") {
		t.Fatal("expected engaged after SetEngagement")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", time.Time{}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected idle after clear")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(-time.Second)); err != nil {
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
	s := openMem(t)
	defer s.Close()
	now := time.Now()

	if err := s.SetLastReply("jid1", "", "rid-1", "folderA"); err != nil {
		t.Fatal(err)
	}
	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := s.LastReplyID("jid1", ""); got != "rid-1" {
		t.Fatalf("last_reply_id = %q", got)
	}
	if !engagedNow(s, "jid1", "") {
		t.Fatal("expected engaged")
	}
	if err := s.BumpEngagement("jid1", "", "folderA", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got := s.LastReplyID("jid1", ""); got != "rid-1" {
		t.Fatalf("last_reply_id should be preserved, got %q", got)
	}
	if engagedNow(s, "jid1", "") {
		t.Fatal("expected cleared")
	}
}

// The window names its folder with no prior reply: BumpEngagement writes both.
// A SetEngagement on a fresh (jid, topic) still surfaces the folder.
func TestEngagement_WindowNamesItsFolder(t *testing.T) {
	s := openMem(t)
	defer s.Close()
	now := time.Now()

	if e, live := s.Engagement("jid1", ""); live || e.Folder != "" {
		t.Fatalf("empty case = %q, live=%v", e.Folder, live)
	}

	if err := s.BumpEngagement("jid1", "", "folderA", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if e, live := s.Engagement("jid1", ""); !live || e.Folder != "folderA" {
		t.Fatalf("engaged folder (no prior reply) = %q live=%v, want folderA", e.Folder, live)
	}
}

// engagedNow reports whether (jid, topic) has a live window.
func engagedNow(s *Store, jid, topic string) bool {
	_, live := s.Engagement(jid, topic)
	return live
}

func openMem(t *testing.T) *Store {
	t.Helper()
	s, err := OpenMem()
	if err != nil {
		t.Fatalf("OpenMem: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
