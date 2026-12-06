package turns

import (
	"context"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func engagementTurn(t *testing.T, s *store.Store, turnID string) chats.EngagementTurn {
	t.Helper()
	tc, ok := TurnContextOf(s, turnID)
	if !ok {
		t.Fatalf("turn %s is not bound", turnID)
	}
	return chats.EngagementTurn{TurnID: turnID, StartedAt: tc.StartedAt, Trigger: tc.Trigger, ChatJID: tc.ChatJID, Topic: tc.Topic}
}

func TestEngagementRenewalPreservesExplicitDisengage(t *testing.T) {
	s := storetest.OpenMem(t)
	t.Cleanup(func() { s.Close() })
	const jid = "slack:T/C"
	const folder = "eng"
	if err := groups.PutGroupRow(s, core.Group{Folder: folder}); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour)
	if _, err := OpenTurnContext(s, "old", folder, "one", jid, "user", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := chats.BumpEngagement(s, jid, "one", folder, time.Time{}); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{jid, "one"}, {jid, "two"}, {"slack:T/OTHER", "one"}} {
		if err := chats.RenewEngagement(s, engagementTurn(t, s, "old"), pair[0], pair[1], folder, until); err != nil {
			t.Fatal(err)
		}
		if _, live := chats.ReadEngagement(s, pair[0], pair[1]); live {
			t.Fatalf("old turn reopened %v", pair)
		}
	}
	if _, err := OpenTurnContext(s, "other-topic", folder, "two", jid, "user", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := chats.RenewEngagement(s, engagementTurn(t, s, "other-topic"), jid, "two", folder, until); err != nil {
		t.Fatal(err)
	}
	if _, live := chats.ReadEngagement(s, jid, "two"); !live {
		t.Fatal("disengage leaked into another topic")
	}
	if _, err := OpenTurnContext(s, "other-jid", folder, "one", "slack:T/OTHER", "user", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := chats.RenewEngagement(s, engagementTurn(t, s, "other-jid"), "slack:T/OTHER", "one", folder, until); err != nil {
		t.Fatal(err)
	}
	if _, live := chats.ReadEngagement(s, "slack:T/OTHER", "one"); !live {
		t.Fatal("disengage leaked into another chat")
	}
	if err := chats.BumpEngagement(s, jid, "one", folder, until); err != nil {
		t.Fatal(err)
	}
	if _, live := chats.ReadEngagement(s, jid, "one"); !live {
		t.Fatal("explicit engage failed")
	}
	if _, err := OpenTurnContext(s, "timed", folder, "idle", jid, "timed-isolated:task", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := chats.RenewEngagement(s, engagementTurn(t, s, "timed"), jid, "idle", folder, until); err != nil {
		t.Fatal(err)
	}
	if _, live := chats.ReadEngagement(s, jid, "idle"); live {
		t.Fatal("timed turn engaged an idle conversation")
	}
}

type disengageBeforeRenewal struct {
	objstore.Store
	jid     string
	topic   string
	folder  string
	cleared bool
}

func (s *disengageBeforeRenewal) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	if !s.cleared {
		for _, w := range writes {
			if w.Entity == schema.ChatReplyState && w.Attrs[schema.AttrReplyEngagedUntil] != "" {
				s.cleared = true
				if err := chats.BumpEngagement(store.NewOver(s.Store), s.jid, s.topic, s.folder, time.Time{}); err != nil {
					return false, err
				}
				break
			}
		}
	}
	return s.Store.GuardedBatch(ctx, checks, writes)
}

func TestEngagementRenewalLosesToConcurrentDisengage(t *testing.T) {
	for _, test := range []struct {
		destination string
		cleared     bool
	}{{"root", false}, {"new-thread", false}, {"root", true}, {"new-thread", true}} {
		t.Run(test.destination, func(t *testing.T) {
			destination := test.destination
			s := storetest.OpenMem(t)
			t.Cleanup(func() { s.Close() })
			const jid = "slack:T/C"
			const folder = "eng"
			if err := groups.PutGroupRow(s, core.Group{Folder: folder}); err != nil {
				t.Fatal(err)
			}
			if test.cleared {
				if err := chats.BumpEngagement(s, jid, "root", folder, time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := OpenTurnContext(s, "turn", folder, "root", jid, "user", "", nil); err != nil {
				t.Fatal(err)
			}
			if err := chats.SetLastReply(s, jid, destination, "reply", folder); err != nil {
				t.Fatal(err)
			}
			concurrent := &disengageBeforeRenewal{Store: s.Obj(), jid: jid, topic: "root", folder: folder}
			if err := chats.RenewEngagement(store.NewOver(concurrent), engagementTurn(t, s, "turn"), jid, destination, folder, time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if !concurrent.cleared {
				t.Fatal("concurrent clear did not run")
			}
			if _, live := chats.ReadEngagement(s, jid, destination); live {
				t.Fatal("renewal overwrote concurrent disengage")
			}
		})
	}
}

func TestFreshEngagementRetiresDisengageAfterExpiry(t *testing.T) {
	for _, topic := range []string{"", "thread"} {
		for _, mode := range []string{"explicit", "renewal"} {
			t.Run(topic+"/"+mode, func(t *testing.T) {
				s := storetest.OpenMem(t)
				t.Cleanup(func() { s.Close() })
				const jid = "slack:T/C"
				const folder = "eng"
				if err := groups.PutGroupRow(s, core.Group{Folder: folder}); err != nil {
					t.Fatal(err)
				}
				if err := chats.BumpEngagement(s, jid, topic, folder, time.Time{}); err != nil {
					t.Fatal(err)
				}
				until := time.Now().Add(time.Hour)
				if mode == "explicit" {
					if err := chats.BumpEngagement(s, jid, topic, folder, until); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := OpenTurnContext(s, "fresh", folder, topic, jid, "user", "", nil); err != nil {
						t.Fatal(err)
					}
					if err := chats.RenewEngagement(s, engagementTurn(t, s, "fresh"), jid, topic, folder, until); err != nil {
						t.Fatal(err)
					}
				}
				key, err := chats.ReplyStateKey(jid, topic)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.WriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Update, Entity: schema.ChatReplyState, Key: key, Attrs: map[string]string{schema.AttrReplyEngagedUntil: core.TS(time.Now().Add(-time.Second))}}); err != nil {
					t.Fatal(err)
				}
				if _, live := chats.ReadEngagement(s, jid, topic); live {
					t.Fatal("engagement did not expire")
				}
				checkTopic := topic
				if checkTopic == "" {
					checkTopic = "child-thread"
				}
				if stopped, err := chats.ThreadDisengaged(s, jid, checkTopic); err != nil || stopped {
					t.Fatalf("fresh engagement retained old stop after expiry: stopped=%v err=%v", stopped, err)
				}
			})
		}
	}
}
