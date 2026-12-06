package folders

import (
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/storetest"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

func openTurnEntities(t *testing.T) *store.Store {
	t.Helper()
	s := storetest.OpenMem(t)
	if err := groups.PutGroupRow(s, core.Group{Folder: "demo"}); err != nil {
		t.Fatal(err)
	}
	return s
}
