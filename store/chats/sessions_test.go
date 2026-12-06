package chats

import (
	"errors"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/storetest"
)

func TestForkTopic_WritesLineage(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := ForkTopic(s, "main", "", "#deploy", "child-uuid-1", false); err != nil {
		t.Fatalf("ForkTopic: %v", err)
	}
	lin, ok := TopicLineage(s, "main", "#deploy")
	if !ok {
		t.Fatal("TopicLineage: row missing after fork")
	}
	if lin.ParentTopic == nil || *lin.ParentTopic != "" {
		t.Errorf("parent_topic = %v, want \"\"", lin.ParentTopic)
	}
	if lin.ForkedAt == "" || lin.ObservedCursor == "" {
		t.Errorf("forked_at=%q observed_cursor=%q both must be seeded",
			lin.ForkedAt, lin.ObservedCursor)
	}
	sid, ok := GetSession(s, "main", "#deploy")
	if !ok || sid != "child-uuid-1" {
		t.Errorf("GetSession child: ok=%v sid=%q, want true/child-uuid-1", ok, sid)
	}
}

func TestForkTopic_ErrExistsNoForce(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := ForkTopic(s, "main", "", "#deploy", "uuid-a", false); err != nil {
		t.Fatal(err)
	}
	err = ForkTopic(s, "main", "", "#deploy", "uuid-b", false)
	if !errors.Is(err, core.ErrTopicExists) {
		t.Errorf("err = %v, want ErrTopicExists", err)
	}
	sid, _ := GetSession(s, "main", "#deploy")
	if sid != "uuid-a" {
		t.Errorf("session id changed: %q, want uuid-a", sid)
	}
}

func TestForkTopic_ForceOverwrites(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := ForkTopic(s, "main", "", "#deploy", "uuid-a", false); err != nil {
		t.Fatal(err)
	}
	if err := ForkTopic(s, "main", "#hotfix", "#deploy", "uuid-b", true); err != nil {
		t.Fatal(err)
	}
	sid, _ := GetSession(s, "main", "#deploy")
	if sid != "uuid-b" {
		t.Errorf("session id = %q, want uuid-b after force", sid)
	}
	lin, _ := TopicLineage(s, "main", "#deploy")
	if lin.ParentTopic == nil || *lin.ParentTopic != "#hotfix" {
		t.Errorf("parent_topic = %v, want #hotfix after force", lin.ParentTopic)
	}
}

// ROUTING.md: EnsureTopicLineage returns inserted=true exactly on the
// row-creating call. The gateway uses that signal to decide whether
// to cp the parent session file.
func TestEnsureTopicLineage_InsertedFlag(t *testing.T) {
	s, err := store.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ins, err := EnsureTopicLineage(s, "main", "#deploy", "", "uuid-1")
	if err != nil || !ins {
		t.Fatalf("first call: inserted=%v err=%v, want true/nil", ins, err)
	}
	ins, err = EnsureTopicLineage(s, "main", "#deploy", "", "uuid-2")
	if err != nil || ins {
		t.Errorf("second call: inserted=%v err=%v, want false/nil", ins, err)
	}
	// Main topic ("") is skipped — no row, no insert.
	ins, err = EnsureTopicLineage(s, "main", "", "", "uuid-3")
	if err != nil || ins {
		t.Errorf("main topic: inserted=%v err=%v, want false/nil", ins, err)
	}
}

func TestSessionState(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()

	SetSession(s, "main", "", "sess-1")
	if got, ok := GetSession(s, "main", ""); !ok || got != "sess-1" {
		t.Fatalf("expected sess-1, got %q", got)
	}

	DeleteSession(s, "main", "")
	if got, _ := GetSession(s, "main", ""); got != "" {
		t.Fatalf("expected empty after delete, got %q", got)
	}
}
