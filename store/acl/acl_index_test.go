package acl

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/storetest"
)

func TestACLWildcardIndexReadsOnlyWildcardRows(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	for i := range 40 {
		if err := AddACLRow(s, core.ACLRow{Principal: fmt.Sprintf("google:user%d", i), Action: "mcp:*", Scope: "demo/**"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	wild := core.ACLRow{Principal: "google:*", Action: "interact", Scope: "demo", Effect: EffectDeny}
	if err := AddACLRow(s, wild, ""); err != nil {
		t.Fatal(err)
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	reader := store.NewOver(c)
	rows, err := ACLWildcardRows(reader)
	if err != nil || len(rows) != 1 || rows[0].Principal != wild.Principal || rows[0].Effect != EffectDeny || c.Rows != 2 {
		t.Fatalf("wild rows=%v reads=%d err=%v", rows, c.Rows, err)
	}
	if err := RemoveACLRow(s, wild, ""); err != nil {
		t.Fatal(err)
	}
	c.Rows = 0
	rows, err = ACLWildcardRows(reader)
	if err != nil || len(rows) != 0 || c.Rows != 0 {
		t.Fatalf("revoked rows=%v reads=%d err=%v", rows, c.Rows, err)
	}
}

type aclMigrationFault struct {
	objstore.Store
	fail bool
}

func (r *aclMigrationFault) GuardedBatch(ctx context.Context, checks []objstore.Check, writes []objstore.Write) (bool, error) {
	for _, w := range writes {
		if r.fail && w.Entity == objstore.IndexEntity && w.Key.Partition == "migrations" && w.Key.Sort == "acl-wildcard-v1" {
			r.fail = false
			return false, errors.New("marker unavailable")
		}
	}
	return r.Store.GuardedBatch(ctx, checks, writes)
}
func TestACLWildcardMigrationValidatesAndResumes(t *testing.T) {
	s, raw := storetest.OpenRaw(t)
	defer s.Close()
	ctx := t.Context()
	if err := s.WriteEntities(ctx, nil, objstore.Write{Op: objstore.Delete, Entity: objstore.IndexEntity, Key: objstore.Key{Partition: "migrations", Sort: schema.ACLWildcardMigration}}); err != nil {
		t.Fatal(err)
	}
	bad := objstore.Key{Partition: schema.OwnerRoutd, Sort: "google:*"}
	if ok, err := raw.GuardedBatch(ctx, nil, []objstore.Write{{Op: objstore.Put, Entity: schema.ACL, Key: bad, Attrs: map[string]string{}}}); err != nil || !ok {
		t.Fatalf("seed %v %v", ok, err)
	}
	if err := MigrateACLWildcard(ctx, s); err == nil {
		t.Fatal("invalid legacy coordinate accepted")
	}
	marker := objstore.Key{Partition: "migrations", Sort: "acl-wildcard-v1"}
	if _, done, err := s.ItemAt(ctx, objstore.IndexEntity, marker); err != nil || done {
		t.Fatalf("invalid migration marked done=%v err=%v", done, err)
	}
	row := aclDefaults(core.ACLRow{Principal: "google:*", Action: "interact", Scope: "demo"})
	key, _ := aclKey(row)
	if ok, err := raw.GuardedBatch(ctx, nil, []objstore.Write{{Op: objstore.Delete, Entity: schema.ACL, Key: bad}, {Op: objstore.Put, Entity: schema.ACL, Key: key, Attrs: aclAttrs(row)}}); err != nil || !ok {
		t.Fatalf("repair %v %v", ok, err)
	}
	fault := &aclMigrationFault{Store: s.Obj(), fail: true}
	if err := MigrateACLWildcard(ctx, store.NewOver(fault)); err == nil {
		t.Fatal("marker failure hidden")
	}
	if err := MigrateACLWildcard(ctx, store.NewOver(fault)); err != nil {
		t.Fatal(err)
	}
	rows, err := ACLWildcardRows(s)
	if err != nil || len(rows) != 1 || rows[0].Principal != row.Principal {
		t.Fatalf("migrated rows=%v err=%v", rows, err)
	}
	c := &storetest.ReadCounter{Store: s.Obj()}
	if err := MigrateACLWildcard(ctx, store.NewOver(c)); err != nil || c.Rows != 1 {
		t.Fatalf("repeat reads=%d err=%v", c.Rows, err)
	}
}

var errACLRead = errors.New("unavailable")

type aclReadFault struct {
	objstore.Store
	entity string
}

func (r aclReadFault) Query(ctx context.Context, q objstore.Query) ([]objstore.Item, error) {
	if q.Entity == r.entity {
		return nil, errACLRead
	}
	return r.Store.Query(ctx, q)
}
func TestACLWildcardIndexFailsClosed(t *testing.T) {
	s := storetest.OpenMem(t)
	defer s.Close()
	row := core.ACLRow{Principal: "google:*", Action: "interact", Scope: "demo", Effect: EffectDeny}
	if err := AddACLRow(s, row, ""); err != nil {
		t.Fatal(err)
	}
	for _, entity := range []string{objstore.IndexEntity, schema.ACL} {
		if rows, err := ACLWildcardRows(store.NewOver(aclReadFault{Store: s.Obj(), entity: entity})); !errors.Is(err, errACLRead) || len(rows) != 0 {
			t.Fatalf("%s rows=%v err=%v", entity, rows, err)
		}
	}
	key, _ := aclKey(row)
	if ok, err := s.TryWriteEntities(t.Context(), nil, objstore.Write{Op: objstore.Put, Entity: schema.ACL, Key: key, Attrs: map[string]string{}, Cond: objstore.Cond{Item: objstore.ItemAbsent}}); err != nil || ok {
		t.Fatalf("refused write %v %v", ok, err)
	}
	rows, err := ACLWildcardRows(s)
	if err != nil || len(rows) != 1 || rows[0].Effect != EffectDeny {
		t.Fatalf("refusal lost deny %v %v", rows, err)
	}
}
