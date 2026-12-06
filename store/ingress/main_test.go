package ingress

import (
	"testing"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
	"github.com/kronael/arizuko/store"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

func seedFolder(t *testing.T, s *store.Store, folder string) {
	t.Helper()
	if err := store.PutGroupRow(s, core.Group{Folder: folder}); err != nil {
		t.Fatalf("PutGroup(%q): %v", folder, err)
	}
}
