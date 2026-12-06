package ingress

import (
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/groups"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

func seedFolder(t *testing.T, s *store.Store, folder string) {
	t.Helper()
	if err := groups.PutGroupRow(s, core.Group{Folder: folder}); err != nil {
		t.Fatalf("PutGroup(%q): %v", folder, err)
	}
}
