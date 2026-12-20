package feeds

// message_activity.go holds the activity feed: the newest messages across every
// chat, the one read that has no coordinate at all.
//
// ONE CONSTANT PARTITION, sorted by the message's own position: answering from
// the chats themselves transferred 10,525 items on krons to show 1,000. It
// carries the PROJECTION, not a pointer, because this page renders a thousand
// rows; the fields are exactly what the HTTP surface serves.
//
// RETENTION IS THIRTY DAYS: an index with no drainage is the mistake
// `turn_context` records. Thirty holds about 2,200 items on the busiest
// instance, two full pages of the thousand this feed serves, and the page has
// never asked for a message older than its second page.

import (
	"context"
	"fmt"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/schema"
)

// ActivityRetention is how far back the feed keeps a message (file header).
const ActivityRetention = 30 * 24 * time.Hour

// ActivityRow is one line of the cross-chat feed.
type ActivityRow struct {
	Cursor    string
	Timestamp string
	Source    string
	ChatJID   string
	Sender    string
	Verb      string
	Preview   string
}

// RecentActivity answers the newest messages across every chat, newest first,
// optionally paged by an instant the caller has already read past.
func RecentActivity(ctx context.Context, s *store.Store, before string, limit int) ([]ActivityRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	key := objstore.KeyPredicate{}
	if before != "" {
		// A bare instant sorts below every key at it, so this is
		// `timestamp < before`.
		key = objstore.KeyPredicate{Op: objstore.LtKey, Value: before}
	}
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.MessageActivity, Partition: schema.ActivityPartition, Key: key,
		Descending: true, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("read the activity feed: %w", err)
	}
	out := make([]ActivityRow, 0, len(items))
	for _, it := range items {
		ts, _, _ := schema.MsgCoord(it.Key.Sort)
		out = append(out, ActivityRow{
			Cursor:    it.Key.Sort,
			Timestamp: ts,
			Source:    it.Attrs[schema.AttrActSource],
			ChatJID:   it.Attrs[schema.AttrActChatJID],
			Sender:    it.Attrs[schema.AttrActSender],
			Verb:      it.Attrs[schema.AttrActVerb],
			Preview:   it.Attrs[schema.AttrActPreview],
		})
	}
	return out, nil
}

// DailyVolume answers how many human messages each of the last `days` days
// carried, newest day first: the usage page's histogram. It reads the feed so
// the window is a key range; bot rows are excluded HERE, by the owner, so no
// caller can widen the count to the agent's own output.
func DailyVolume(ctx context.Context, s *store.Store, days int) (map[string]int, error) {
	if days <= 0 {
		days = 7
	}
	from := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.MessageActivity, Partition: schema.ActivityPartition,
		Key:     objstore.KeyPredicate{Op: objstore.GeKey, Value: core.TS(from)},
		Where:   []objstore.Cmp{{Attr: schema.AttrActBot, Op: objstore.Absent}},
		Project: []string{},
	})
	if err != nil {
		return nil, fmt.Errorf("read the message volume: %w", err)
	}
	out := map[string]int{}
	for _, it := range items {
		ts, _, ok := schema.MsgCoord(it.Key.Sort)
		if !ok || len(ts) < len("2006-01-02") {
			continue
		}
		out[ts[:len("2006-01-02")]]++
	}
	return out, nil
}

// SweepActivity removes feed entries older than the retention window and
// answers how many went. It runs on the hourly housekeeping tick; a delete
// names one item, so the sweep reads the range and then removes it.
func SweepActivity(ctx context.Context, s *store.Store, now time.Time) (int, error) {
	cutoff := now.Add(-ActivityRetention)
	items, err := s.Obj().Query(ctx, objstore.Query{
		Entity: schema.MessageActivity, Partition: schema.ActivityPartition,
		Key:     objstore.KeyPredicate{Op: objstore.LtKey, Value: core.TS(cutoff)},
		Project: []string{},
	})
	if err != nil {
		return 0, fmt.Errorf("read the activity feed's tail: %w", err)
	}
	writes := make([]objstore.Write, 0, len(items))
	for _, it := range items {
		writes = append(writes, objstore.Write{
			Op: objstore.Delete, Entity: schema.MessageActivity, Key: it.Key,
		})
	}
	if len(writes) == 0 {
		return 0, nil
	}
	return s.ApplyInChunks(ctx, "sweep the activity feed", writes)
}
