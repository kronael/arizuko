package store

import (
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
)

func TestLegacyCapacityTurn(t *testing.T) {
	for _, newer := range []bool{false, true} {
		t.Run(map[bool]string{false: "unread", true: "newer cursor"}[newer], func(t *testing.T) {
			s := openTurnEntities(t)
			ctx := t.Context()
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			input := MsgStamp(core.TS(now), "input")
			later := MsgStamp(core.TS(now.Add(time.Second)), "later")
			chat := "web:legacy"
			if newer {
				if err := s.SetAgentCursor(chat, later); err != nil {
					t.Fatal(err)
				}
			}
			key := objstore.Key{Partition: OwnerRoutd, Sort: "legacy"}
			err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Put, Entity: TurnContexts, Key: key,
				Attrs: map[string]string{attrTurnState: "waiting_capacity", attrTurnFolder: "demo",
					attrTurnChatJID: chat, "attempt_id": "old", "input_last": input,
					"next_attempt_at": core.TS(now), AttrTurnStartedAt: core.TS(now),
					"capacity_failures": "1", "status_owed": "waiting"}})
			if err != nil {
				t.Fatal(err)
			}
			read := func() TurnContext {
				t.Helper()
				tc, ok, err := s.ReadTurnContext(ctx, "legacy")
				if err != nil || !ok {
					t.Fatalf("read: %v %v", ok, err)
				}
				return tc
			}
			tc := read()
			if tc.State != TurnPendingRetry || !IsActiveTurnState("waiting_capacity") {
				t.Fatalf("state: %+v", tc)
			}
			live, err := s.RunningTurns()
			if err != nil || len(live) != 1 {
				t.Fatalf("live: %+v %v", live, err)
			}
			due, err := s.DeferredTurns(ctx, now)
			if err != nil || len(due) != 1 {
				t.Fatalf("due: %+v %v", due, err)
			}
			if ok, err := s.ClaimDeferredTurn(ctx, tc, "new", now.Add(-time.Second)); err != nil || ok {
				t.Fatalf("early claim: %v %v", ok, err)
			}
			stale := tc
			stale.Revision = "stale"
			if ok, err := s.ClaimDeferredTurn(ctx, stale, "new", now); err != nil || ok {
				t.Fatalf("stale claim: %v %v", ok, err)
			}
			if ok, err := s.RequeueDeferredTurn(ctx, stale, now.Add(time.Minute)); err != nil || ok {
				t.Fatalf("stale requeue: %v %v", ok, err)
			}
			if err := s.AcknowledgeTurnStatus(ctx, tc); err != nil {
				t.Fatal(err)
			}
			tc = read()
			if tc.StatusOwed != "" {
				t.Fatalf("ack: %+v", tc)
			}
			if newer {
				if ok, err := s.RequeueDeferredTurn(ctx, tc, now.Add(time.Minute)); err != nil || !ok {
					t.Fatalf("requeue: %v %v", ok, err)
				}
				tc = read()
			}
			if ok, err := s.ClaimDeferredTurn(ctx, tc, "new", now.Add(time.Minute)); err != nil || !ok {
				t.Fatalf("claim: %v %v", ok, err)
			}
			cursor, err := s.AgentCursor(chat)
			want := input
			if newer {
				want = later
			}
			if err != nil || cursor != want {
				t.Fatalf("cursor: %q want %q: %v", cursor, want, err)
			}
		})
	}
}

func TestLegacyCapacityFinishAndRetire(t *testing.T) {
	for _, retire := range []bool{false, true} {
		t.Run(map[bool]string{false: "finish", true: "retire"}[retire], func(t *testing.T) {
			s := openTurnEntities(t)
			ctx := t.Context()
			key := objstore.Key{Partition: OwnerRoutd, Sort: "legacy"}
			err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Put, Entity: TurnContexts, Key: key,
				Attrs: map[string]string{attrTurnState: "waiting_capacity", attrTurnFolder: "demo", "attempt_id": "old"}})
			if err != nil {
				t.Fatal(err)
			}
			tc, ok, err := s.ReadTurnContext(ctx, "legacy")
			if err != nil || !ok {
				t.Fatalf("read: %v %v", ok, err)
			}
			if retire {
				n, err := s.retireFolderTurns(ctx, "demo")
				if err != nil || n != 1 {
					t.Fatalf("retire: %d %v", n, err)
				}
			} else if ok, err := s.FinishControlledTurn(ctx, tc, nil, nil); err != nil || !ok {
				t.Fatalf("finish: %v %v", ok, err)
			}
			tc, ok, err = s.ReadTurnContext(ctx, "legacy")
			if err != nil || !ok || tc.State != TurnDone {
				t.Fatalf("finished: %+v %v %v", tc, ok, err)
			}
		})
	}
}
