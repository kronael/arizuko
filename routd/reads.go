package routd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/ipc"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/ingress"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/schema"
)

// reads.go holds the routd.DB query methods behind the agent's read/manage
// MCP tools and their /v1 twins.

// MessagesBefore returns rows for one chat_jid older than `before`, oldest
// first; before="" → now.
func (d *DB) MessagesBefore(jid, before string, limit int) ([]core.Message, error) {
	t, err := readStoredInstant(before)
	if err != nil {
		return nil, err
	}
	return messages.MessagesBefore(d.Store, jid, t, limit)
}

// MessagesByThread returns rows for one (chat_jid, topic), newest first;
// before="" → now.
func (d *DB) MessagesByThread(jid, topic, before string, limit int) ([]core.Message, error) {
	t, err := readStoredInstant(before)
	if err != nil {
		return nil, err
	}
	return messages.MessagesByThread(d.Store, jid, topic, t, limit)
}

// lastTopicInput is the newest inbound row of (jid, topic) older than cursor;
// routd's own rows, its progress lines among them, are not the conversation
// speaking. A row of the main topic stores no topic attribute.
func (d *DB) lastTopicInput(ctx context.Context, jid, topic, cursor string) (core.Message, bool, error) {
	inTopic := objstore.Cmp{Attr: "topic", Op: objstore.Eq, Value: topic}
	if topic == "" {
		inTopic = objstore.Cmp{Attr: "topic", Op: objstore.Absent}
	}
	items, err := d.Obj().Query(ctx, objstore.Query{
		Entity: schema.Messages, Partition: jid,
		Key:        objstore.KeyPredicate{Op: objstore.LtKey, Value: cursor},
		Where:      []objstore.Cmp{inTopic, {Attr: schema.AttrMsgBot, Op: objstore.Absent}},
		Descending: true, Limit: 1,
	})
	if err != nil {
		return core.Message{}, false, fmt.Errorf("read the newest input of %s#%s: %w", jid, topic, err)
	}
	if len(items) == 0 {
		return core.Message{}, false, nil
	}
	return messages.MessageFrom(items[0]), true, nil
}

// JIDRoutedToFolder reports whether jid's default route target is folder or a
// descendant of it.
func (d *DB) JIDRoutedToFolder(jid, folder string) bool {
	target := routes.DefaultFolderForJID(d.Store, jid)
	if target == "" {
		return false
	}
	return groupfolder.Contains(folder, target)
}

// JIDRoutableToFolder reports whether folder (or a descendant) is the target
// of any route matching jid with the verb predicate ignored — what lets a
// mention-only sub-folder agent reply.
func (d *DB) JIDRoutableToFolder(jid, folder string) bool {
	return routes.RoutableToFolder(d.Store, jid, folder)
}

// ErrNoRoute is what GetRoute answers for an id the table does not hold.
var ErrNoRoute = errors.New("routd: no such route")

// GetRoute returns one route by id: ErrNoRoute when absent (404) vs a real
// store error (500) — callers MUST distinguish them with errors.Is, and
// routes.ErrRouteIDAmbiguous is a third answer they owe a 409.
func (d *DB) GetRoute(id int64) (core.Route, error) {
	r, ok, err := routes.RouteByID(d.Store, id)
	if err != nil {
		return core.Route{}, err
	}
	if !ok {
		return core.Route{}, ErrNoRoute
	}
	return r, nil
}

// WebRouteOwner reports which folder owns an exact path_prefix row, if any
// (set_web_route first-claim).
func (d *DB) WebRouteOwner(pathPrefix string) (string, bool) {
	routes, err := ingress.AllWebRoutes(d.Store)
	if err != nil {
		return "", false
	}
	for _, r := range routes {
		if r.PathPrefix == pathPrefix {
			return r.Folder, true
		}
	}
	return "", false
}

// ErroredChats lists chats flagged errored whose resolved folder is owned by
// `folder` (isRoot sees all), scoped by the live route resolution. The scope
// filter runs before the counts, so only a flagged, visible chat costs a read
// — the store has no join.
func (d *DB) ErroredChats(folder string, isRoot bool) ([]ipc.ErroredChat, error) {
	jids, err := chats.ErroredChatJIDs(d.Store)
	if err != nil {
		return nil, err
	}
	var out []ipc.ErroredChat
	for _, jid := range jids {
		ec := ipc.ErroredChat{ChatJID: jid, RoutedTo: routes.DefaultFolderForJID(d.Store, jid)}
		if !isRoot && ec.RoutedTo != folder && !strings.HasPrefix(ec.RoutedTo, folder+"/") {
			continue
		}
		// The count is inbound rows; the instant is the newest row of any kind.
		count, lastAt, err := messages.ChatActivity(context.Background(), d.Store, jid)
		if err != nil {
			return out, err
		}
		ec.Count, ec.LastAt = count, lastAt
		out = append(out, ec)
	}
	return out, nil
}
