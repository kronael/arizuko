// Package discstore is discd's own storage beside the chanstore set: the
// catch-up cursor (discd/README.md § Catch-up). It holds no SQL and no DDL;
// every method is objstore's two primitives, and the daemon that constructs it
// chooses the driver (objstore/README.md).
package discstore

import (
	"context"
	"fmt"
	"strconv"

	"github.com/kronael/arizuko/objstore"
)

// InboundCursors holds one item per Discord channel or thread, addressed by
// that channel's own JID (a thread is its own channel), carrying the newest
// Discord message id routd accepted from it.
const InboundCursors = "inbound_cursors"

// Entities is the set a driver must serve before discd boots.
var Entities = []string{InboundCursors}

// cursorPartition is the one partition every cursor lives in: the catch-up on
// connect reads the whole set, and a query without a partition is refused.
const cursorPartition = "cursors"

const attrID = "id"

// idWidth is the decimal width of a uint64, so a zero-padded snowflake orders
// as a string the way it orders as a number.
const idWidth = 20

func init() { objstore.OrderedAttr(InboundCursors, attrID, idWidth) }

// Store answers discd's cursor questions out of the object store it was handed.
type Store struct{ s objstore.Store }

// New wraps a driver. This package never names which.
func New(s objstore.Store) *Store { return &Store{s: s} }

func cursorKey(jid string) objstore.Key { return objstore.Key{Partition: cursorPartition, Sort: jid} }

// Advance records id as the newest message in the channel jid that routd
// accepted or discd posted.
// It never moves a cursor back: gateway events arrive on concurrent handlers,
// so an older id can land after a newer one.
func (s *Store) Advance(ctx context.Context, jid string, id uint64) error {
	attrs := map[string]string{attrID: fmt.Sprintf("%0*d", idWidth, id)}
	created, err := s.s.GuardedBatch(ctx, nil, []objstore.Write{{
		Op: objstore.Put, Entity: InboundCursors, Key: cursorKey(jid), Attrs: attrs,
		Cond: objstore.Cond{Item: objstore.ItemAbsent},
	}})
	if err != nil {
		return fmt.Errorf("create the cursor of %s: %w", jid, err)
	}
	if created {
		return nil
	}
	if _, err := s.s.GuardedBatch(ctx, nil, []objstore.Write{{
		Op: objstore.Update, Entity: InboundCursors, Key: cursorKey(jid), Attrs: attrs,
		Cond: objstore.Cond{Where: []objstore.Cmp{{Attr: attrID, Op: objstore.Lt, Value: attrs[attrID]}}},
	}}); err != nil {
		return fmt.Errorf("advance the cursor of %s: %w", jid, err)
	}
	return nil
}

// Cursors answers every recorded cursor, keyed by channel JID.
func (s *Store) Cursors(ctx context.Context) (map[string]uint64, error) {
	items, err := s.s.Query(ctx, objstore.Query{Entity: InboundCursors, Partition: cursorPartition})
	if err != nil {
		return nil, fmt.Errorf("read the cursors: %w", err)
	}
	cursors := make(map[string]uint64, len(items))
	for _, it := range items {
		id, err := strconv.ParseUint(it.Attrs[attrID], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("cursor of %s: %w", it.Key.Sort, err)
		}
		cursors[it.Key.Sort] = id
	}
	return cursors, nil
}
