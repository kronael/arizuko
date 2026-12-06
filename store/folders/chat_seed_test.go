package folders

import (
	"context"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/storetest"
)

func TestSeedChatSettingsGrantsOnlyOnEmptyACL(t *testing.T) {
	ctx := context.Background()
	t.Run("fresh and revoked", func(t *testing.T) {
		s := storetest.OpenMem(t)
		if err := SeedRoutdFloor(ctx, s.Obj()); err != nil {
			t.Fatal(err)
		}
		rows, err := store.ListACL(s, "")
		if err != nil || len(rows) != 0 {
			t.Fatalf("seeded acl rows = %+v, %v", rows, err)
		}
	})
	t.Run("existing acl", func(t *testing.T) {
		s := storetest.OpenMem(t)
		if err := store.AddACLRow(s, core.ACLRow{Principal: "person", Action: "routes:get", Scope: "**", Effect: store.EffectAllow}, ""); err != nil {
			t.Fatal(err)
		}
		if err := SeedRoutdFloor(ctx, s.Obj()); err != nil {
			t.Fatal(err)
		}
		rows, err := store.ListACL(s, "service:dashd")
		if err != nil || len(rows) != 0 {
			t.Fatalf("existing acl gained grants: %+v, %v", rows, err)
		}
	})
}
