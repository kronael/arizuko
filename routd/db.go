package routd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth/surrogate"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/acl"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/folders"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// DB is routd's owner tables: the message/event store + routing rules + turn
// lifecycle + route tokens. routd is the SOLE appender of messages. Times are
// core.TSLayout UTC, computed in Go. The embedded store is the one seam routd
// reaches its tables through; SetSecretKeys on it supplies the SECRETS_KEY
// keyring, and without one a secret read stays ciphertext.
type DB struct {
	*store.Store
	progress       sync.Map
	verdicts       verdictWaiters
	disabledGroups []string

	// nil → no refresh; ConnectorSecrets reads the stored value unchanged
	// (SECURITY.md).
	surrogate *surrogate.Engine

	// release drops the private namespace OpenMem reserved; nil against the
	// instance's own tables.
	release func() error
}

func (d *DB) mutedGroup(folder string) bool {
	for _, f := range d.disabledGroups {
		if strings.EqualFold(f, folder) {
			return true
		}
	}
	return false
}

func (d *DB) sendOutbound(folder string, send func() (string, error)) (string, error) {
	if d.mutedGroup(folder) {
		return "", nil
	}
	return send()
}

// SetSurrogate wires the surrogate-OAuth engine ConnectorSecrets refreshes
// near-expiry credentials with. nil-safe (no refresh).
func (d *DB) SetSurrogate(e *surrogate.Engine) { d.surrogate = e }

// Open dials the endpoint routd's tables live on and makes them: routd is
// their OWNER, and a reader dials and makes nothing (store.OpenOwner). routd
// opens NO sibling owner; every other table is federated over HTTP.
func Open() (*DB, error) {
	h, err := store.Handle(schema.OwnerRoutd)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if err := store.PrepareOwner(ctx, h, schema.OwnerRoutd); err != nil {
		return nil, err
	}
	// The floor writes only into an EMPTY acl, so an operator's manifest is
	// never fought; without it the instance denies everything and comes up
	// healthy (store/folders/seed.go). Folders bind to role:member at group creation
	// (groups.PutGroupRow, BUGS L119); there is no open-time backfill.
	if err := folders.SeedRoutdFloor(ctx, h); err != nil {
		return nil, err
	}
	// The ROW is routd's, so routd writes it, into a store that holds no group
	// at all; `arizuko create` only writes the product's name into the env.
	if err := folders.SeedDefaultGroup(ctx, h, os.Getenv("ARIZUKO_DEFAULT_PRODUCT")); err != nil {
		return nil, err
	}
	d := OpenOver(h)
	if err := d.MigrateStateIndexes(ctx); err != nil {
		return nil, err
	}
	if err := acl.MigrateACLWildcard(ctx, d.Store); err != nil {
		return nil, err
	}
	return d, nil
}

// OpenMem hands ONE test its own private namespace on the endpoint this process
// dials, with routd's entities and its floor made in it. Close drops it.
func OpenMem() (*DB, error) {
	h, release, err := store.TestOwner(schema.OwnerRoutd)
	if err != nil {
		return nil, err
	}
	if err := folders.SeedRoutdFloor(context.Background(), h); err != nil {
		if rerr := release(); rerr != nil {
			return nil, fmt.Errorf("%w (and dropping the namespace: %v)", err, rerr)
		}
		return nil, err
	}
	d := OpenOver(h)
	d.release = release
	return d, nil
}

// Close ends what the open holds.
func (d *DB) Close() error {
	d.verdicts.close()
	if d.release != nil {
		return d.release()
	}
	return nil
}

// GroupExists reports whether folder is a registered group.
func (d *DB) GroupExists(folder string) bool {
	_, ok := groups.GroupByFolder(d.Store, folder)
	return ok
}

// PutMessage appends one message row; routd is the only writer.
func (d *DB) PutMessage(m core.Message) error {
	unlock := lockTurn("\x00append:" + m.ChatJID)
	_, err := messages.AppendMessage(d.Store, m)
	unlock()
	return err
}

// readStoredInstant parses a cursor or bound the caller holds as text; empty
// is the zero time, "no lower bound".
func readStoredInstant(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not an instant", v)
	}
	return t, nil
}

// TopicByID returns the topic of the row MessageByID matches, so a reply to a
// threaded message forks lineage from the parent's topic, not main. A topic
// stored as "<chat jid>/<id>" reads as the bare id; the writer stores the bare
// id, the other spelling is only in rows written before.
func (d *DB) TopicByID(chatJID, id string) string {
	m, _ := messages.MessageByID(d.Store, chatJID, id)
	return strings.TrimPrefix(m.Topic, chatJID+"/")
}

// CountErroredChats counts chats flagged errored — the /status surface.
// chats.errored is the coarse flag; messages.errored is the per-message
// target.
func (d *DB) CountErroredChats() int {
	jids, err := chats.ErroredChatJIDs(d.Store)
	if err != nil {
		return 0
	}
	return len(jids)
}

// GetAgentCursor reads the per-chat high-water mark fed to the agent.
func (d *DB) GetAgentCursor(chatJID string) string {
	cur, err := chats.AgentCursor(d.Store, chatJID)
	if err != nil {
		return ""
	}
	return cur
}

// StickyState returns the @group / #topic navigation pins for a chat.
func (d *DB) StickyState(chatJID string) (group, topic string) {
	g, t, err := chats.StickyPins(d.Store, chatJID)
	if err != nil {
		return "", ""
	}
	return g, t
}

// SetEngagement claims an engagement window for (jid, topic) by folder until
// now+ttl. Un-audited on purpose: its callers are the per-turn claim sites;
// operator writes take SetEngagementAudited.
func (d *DB) SetEngagement(jid, topic, folder string, ttl time.Duration) error {
	return chats.BumpEngagement(d.Store, jid, topic, folder, time.Now().Add(ttl))
}

// SetEngagementAudited is SetEngagement plus its audit_log row in ONE batch —
// the /v1/engagement entrypoint, where this row is the only durable trace. The
// batch is all-or-nothing, so neither half can outlive the other (objstore/README.md).
func (d *DB) SetEngagementAudited(ctx context.Context, jid, topic, folder string, ttl time.Duration, ev audit.Event) error {
	_, rec := audit.WriteFor(ev)
	return chats.BumpEngagementWith(ctx, d.Store, jid, topic, folder, time.Now().Add(ttl), rec)
}

// Engagement is one LIVE engagement window (ROUTING.md). An alias, not a struct:
// a second copy of the four fields is a second place for the shape to drift.
type Engagement = chats.Engagement

// Engaged returns (folder, true) when (jid, topic) has a live engagement.
func (d *DB) Engaged(jid, topic string) (string, bool) {
	e, live := chats.ReadEngagement(d.Store, jid, topic)
	return e.Folder, live
}

// ListEngaged enumerates the live windows visible to folder, newest deadline
// first; an EMPTY folder is the root or a service token and sees the fleet
// (visibleTo). Both filters run in memory: the deadline is TEXT, and a LIKE
// pattern on a folder containing _ or % would silently widen.
func (d *DB) ListEngaged(folder string) ([]Engagement, error) {
	live, err := chats.LiveEngagements(d.Store, time.Now())
	if err != nil {
		return nil, err
	}
	out := []Engagement{}
	for _, e := range live {
		if visibleTo(folder, e.Folder) {
			out = append(out, e)
		}
	}
	return out, nil
}

// TurnContext is a turn's bound run-start context.
type TurnContext = turns.TurnContext

// TurnResultRecorded reports whether submit_turn already recorded an outcome
// for (folder, turn_id), so the run-response backstop lets submit_turn's value
// win. A FAILED read answers false and says so: both consumers act on a false.
func (d *DB) TurnResultRecorded(folder, turnID string) bool {
	recorded, err := turns.TurnResultRecorded(d.Store, folder, turnID)
	if err != nil {
		slog.Error("turn result lookup", "folder", folder, "turn_id", turnID, "err", err)
		return false
	}
	return recorded
}

// SessionID returns the persisted session id for (folder, topic).
func (d *DB) SessionID(folder, topic string) string {
	id, _ := chats.GetSession(d.Store, folder, topic)
	return id
}

// LatestSource returns the adapter that delivered the newest real inbound row
// on a chat, so the Deliverer routes an outbound back the way it came; empty
// when the chat has no sourced inbound.
func (d *DB) LatestSource(jid string) string {
	return messages.LatestSource(context.Background(), d.Store, jid)
}

// OpenOver serves routd from a handle the caller owns and has made the entities
// on; there is no chain to run.
func OpenOver(obj objstore.Store) *DB {
	return &DB{Store: store.NewOver(obj)}
}
