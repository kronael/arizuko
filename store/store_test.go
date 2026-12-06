package store

import (
	"testing"

	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
)

func TestMain(m *testing.M) { dyntest.Main(m) }

func TestOpenMem(t *testing.T) {
	s, err := OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
}

// openMem opens a store holding BOTH owners' entities and the audit record —
// what a real opener makes at boot, through the one applier (PrepareOwner,
// reached from routd/db.go and onbod/db.go). A real opener names the single
// owner whose tables it holds; this stand-in stands in for every one of them,
// so it asks for both.
func openMem(t *testing.T) *Store {
	t.Helper()
	s, err := OpenMem()
	if err != nil {
		t.Fatalf("open a test namespace: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("release the test namespace: %v", err)
		}
	})
	return s
}
