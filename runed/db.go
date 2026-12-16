// Package runed manages per-turn gVisor sandboxes. routd hosts the per-turn MCP
// socket and appends messages. runed bridges each sandbox to that socket.
package runed

// db.go is runed's composition root: the only file in the daemon that names a
// storage driver (objstore/README.md). It prepares entities and migrates work keys
// before any execution worker starts.

import (
	"context"

	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/runed/runstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// DB owns runed's tables. Every read and write is runstore's, embedded so this
// file holds no pass-through method to drift.
type DB struct {
	*runstore.Store

	// obj is the handle this database is served from; audit records through
	// it.
	obj objstore.Store
}

// Open dials the endpoint runed's tables live on and makes them: runed is
// their OWNER, so it is the daemon that makes them; a reader dials and makes
// nothing (store.OpenOwner).
func Open() (*DB, error) {
	h, err := store.Handle(schema.OwnerRuned)
	if err != nil {
		return nil, err
	}
	if err := store.PrepareOwner(context.Background(), h, schema.OwnerRuned, runstore.Entities...); err != nil {
		return nil, err
	}
	d := OpenOver(h)
	if err := d.MigrateStateIndexes(context.Background()); err != nil {
		return nil, err
	}
	return d, nil
}

// OpenOver is runed over a handle the caller already holds. It makes nothing:
// whoever dialled the handle decides whether the tables are there.
func OpenOver(h objstore.Store) *DB {
	return &DB{Store: runstore.New(h), obj: h}
}

// Obj is this database through objstore's two primitives, which is how audit
// reaches it.
func (d *DB) Obj() objstore.Store { return d.obj }
