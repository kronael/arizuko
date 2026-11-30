package routd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kronael/arizuko/audit"
	"github.com/kronael/arizuko/auth/surrogate"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/retry"
	"github.com/kronael/arizuko/store"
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
	h, err := store.Handle(store.OwnerRoutd)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if err := store.PrepareOwner(ctx, h, store.OwnerRoutd); err != nil {
		return nil, err
	}
	// The floor writes only into an EMPTY acl, so an operator's manifest is
	// never fought; without it the instance denies everything and comes up
	// healthy (store/seed.go). Folders bind to role:member at group creation
	// (store.PutGroupRow, BUGS L119); there is no open-time backfill.
	if err := store.SeedRoutdFloor(ctx, h); err != nil {
		return nil, err
	}
	// The ROW is routd's, so routd writes it, into a store that holds no group
	// at all; `arizuko create` only writes the product's name into the env.
	if err := store.SeedDefaultGroup(ctx, h, os.Getenv("ARIZUKO_DEFAULT_PRODUCT")); err != nil {
		return nil, err
	}
	d := OpenOver(h)
	if err := d.MigrateRouteModes(ctx); err != nil {
		return nil, err
	}
	if err := d.MigrateGitHubRouteTopics(ctx); err != nil {
		return nil, err
	}
	if err := d.MigrateMemberSend(ctx); err != nil {
		return nil, err
	}
	if err := d.MigrateGitHubSourceRoutes(ctx); err != nil {
		return nil, err
	}
	if err := d.MigrateChatInputSpan(ctx); err != nil {
		return nil, err
	}
	if err := d.MigrateTurnArchive(ctx); err != nil {
		return nil, err
	}
	if err := d.MigrateStateIndexes(ctx); err != nil {
		return nil, err
	}
	return d, nil
}

// OpenMem hands ONE test its own private namespace on the endpoint this process
// dials, with routd's entities and its floor made in it. Close drops it.
func OpenMem() (*DB, error) {
	h, release, err := store.TestOwner(store.OwnerRoutd)
	if err != nil {
		return nil, err
	}
	if err := store.SeedRoutdFloor(context.Background(), h); err != nil {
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

// PutGroup upserts a group row and binds the folder to role:member in the SAME
// transaction (store.PutGroupRow, the ONE upsert): a folder with no edge
// matches zero allow rows and comes up with no messaging tools (BUGS L119).
func (d *DB) PutGroup(g core.Group) error {
	return d.PutGroupRow(g)
}

// GroupExists reports whether folder is a registered group.
func (d *DB) GroupExists(folder string) bool {
	_, ok := d.GroupByFolder(folder)
	return ok
}

// PutMessage appends one message row; routd is the only writer.
func (d *DB) PutMessage(m core.Message) error {
	unlock := lockTurn("\x00append:" + m.ChatJID)
	_, err := d.AppendMessage(m)
	unlock()
	return err
}

func (d *DB) PutOutboundFailure(m core.Message, failure retry.Failure) (retry.Decision, error) {
	return d.Store.PutOutboundFailure(context.Background(), m, failure)
}

// PutOutbound appends one outbound row and the delivery state it still owes.
// `sent` writes no delivery item, which is what makes it the absence of one.
func (d *DB) PutOutbound(m core.Message, status string) error {
	return d.Store.PutOutbound(context.Background(), m, status)
}

// NewMessagesForChat returns one chat's rows after its watermark, oldest first.
// The cursor is a whole message key, so a row at exactly the cursor instant is
// consumed once.
func (d *DB) NewMessagesForChat(jid, cursor string, limit int) ([]core.Message, error) {
	return d.Store.NewMessagesForChat(context.Background(), jid, cursor, limit)
}

// MessagesSince returns one chat's rows strictly after an instant.
func (d *DB) MessagesSince(chatJID, since string) ([]core.Message, error) {
	t, err := readStoredInstant(since)
	if err != nil {
		return nil, err
	}
	return d.Store.MessagesSince(chatJID, t)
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

// MarkDelivered records that the platform accepted an outbound row: its
// delivery item goes and the platform's own id lands on the message.
func (d *DB) MarkDelivered(m core.Message, platformID string) error {
	return d.Store.MarkDelivered(context.Background(), m, platformID)
}

// DeadLetter moves an outbound row to the terminal state with its failure count.
func (d *DB) DeadLetter(p store.PendingMessage, attempts int) error {
	return d.Store.DeadLetter(context.Background(), p, attempts)
}

// RecordDeliveryFailure records one failure and its retry decision.
func (d *DB) RecordDeliveryFailure(p store.PendingMessage, failure retry.Failure) (int, bool, error) {
	return d.Store.RecordDeliveryFailure(context.Background(), p, failure)
}

// PendingOutbound returns the bot rows still owed a delivery at or before
// cutoff — the outbound retry feed, with each row's attempt count.
func (d *DB) PendingOutbound(cutoff time.Time, limit int) ([]store.PendingMessage, error) {
	return d.Store.PendingOutbound(context.Background(), cutoff, limit)
}

// TopicByID returns the topic of the row MessageByID matches, so a reply to a
// threaded message forks lineage from the parent's topic, not main. A topic
// stored as "<chat jid>/<id>" reads as the bare id; the writer stores the bare
// id, the other spelling is only in rows written before.
func (d *DB) TopicByID(chatJID, id string) string {
	m, _ := d.MessageByID(chatJID, id)
	return strings.TrimPrefix(m.Topic, chatJID+"/")
}

// ClearErrored un-flags a chat's errored rows so dispatch feeds them again. It
// answers how many moved: a retry that retried nothing is not a retry.
func (d *DB) ClearErrored(chatJID string) (int64, error) {
	return d.Store.ClearErrored(context.Background(), chatJID)
}

// MarkMessagesErrored flags a failed run's trigger rows for inspection and cleanup.
func (d *DB) MarkMessagesErrored(msgs []core.Message) error {
	return d.Store.MarkMessagesErrored(context.Background(), msgs)
}

// DeleteErroredMessages drops a chat's errored rows and their index entries.
func (d *DB) DeleteErroredMessages(chatJID string) error {
	_, err := d.Store.DeleteErroredMessages(context.Background(), chatJID)
	return err
}

// CountErroredChats counts chats flagged errored — the /status surface.
// chats.errored is the coarse flag; messages.errored is the per-message
// target.
func (d *DB) CountErroredChats() int {
	jids, err := d.ErroredChatJIDs()
	if err != nil {
		return 0
	}
	return len(jids)
}

// ChatJIDs lists every chat the instance has seen — the partition list the
// startup sweep reads and the archive exports.
func (d *DB) ChatJIDs() ([]string, error) {
	return d.Store.ChatJIDs(context.Background())
}

// SweepActivity drops activity-feed entries past the retention window and
// answers how many went.
func (d *DB) SweepActivity(now time.Time) (int, error) {
	return d.Store.SweepActivity(context.Background(), now)
}

// GetAgentCursor reads the per-chat high-water mark fed to the agent.
func (d *DB) GetAgentCursor(chatJID string) string {
	cur, err := d.AgentCursor(chatJID)
	if err != nil {
		return ""
	}
	return cur
}

// StickyState returns the @group / #topic navigation pins for a chat.
func (d *DB) StickyState(chatJID string) (group, topic string) {
	g, t, err := d.StickyPins(chatJID)
	if err != nil {
		return "", ""
	}
	return g, t
}

// MarkMessagesObserved flags rows observed and stamps routed_to, so an observe
// rule (target=folder?observe) ingests them into the folder's ambient context
// without a turn.
func (d *DB) MarkMessagesObserved(folder string, msgs []core.Message) error {
	return d.Store.MarkMessagesObserved(context.Background(), folder, msgs)
}

// Routes returns the route table in resolve order: seq, then id. Every live
// rule sits at seq 0, so insertion order decides which one answers a chat.
func (d *DB) Routes() ([]core.Route, error) {
	return d.RouteTable()
}

// AddRoute appends one route, returning the id it holds.
func (d *DB) AddRoute(r core.Route) (int64, error) {
	return d.PutRouteRow(r)
}

// SetEngagement claims an engagement window for (jid, topic) by folder until
// now+ttl. Un-audited on purpose: its callers are the per-turn claim sites;
// operator writes take SetEngagementAudited.
func (d *DB) SetEngagement(jid, topic, folder string, ttl time.Duration) error {
	return d.BumpEngagement(jid, topic, folder, time.Now().Add(ttl))
}

// SetEngagementAudited is SetEngagement plus its audit_log row in ONE batch —
// the /v1/engagement entrypoint, where this row is the only durable trace. The
// batch is all-or-nothing, so neither half can outlive the other (objstore/README.md).
func (d *DB) SetEngagementAudited(ctx context.Context, jid, topic, folder string, ttl time.Duration, ev audit.Event) error {
	_, rec := audit.WriteFor(ev)
	return d.BumpEngagementWith(ctx, jid, topic, folder, time.Now().Add(ttl), rec)
}

// Engagement is one LIVE engagement window (ROUTING.md). An alias, not a struct:
// a second copy of the four fields is a second place for the shape to drift.
type Engagement = store.Engagement

// Engaged returns (folder, true) when (jid, topic) has a live engagement.
func (d *DB) Engaged(jid, topic string) (string, bool) {
	e, live := d.Engagement(jid, topic)
	return e.Folder, live
}

// ListEngaged enumerates the live windows visible to folder, newest deadline
// first; an EMPTY folder is the root or a service token and sees the fleet
// (visibleTo). Both filters run in memory: the deadline is TEXT, and a LIKE
// pattern on a folder containing _ or % would silently widen.
func (d *DB) ListEngaged(folder string) ([]Engagement, error) {
	live, err := d.LiveEngagements(time.Now())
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

// PutTurnContext binds a turn to (folder, topic, chat_jid) so late callbacks
// resolve their target from turn_id alone; returnTo is the delegation return
// address. live=false when the turn is ALREADY terminal: a re-fed batch whose
// run completed must NOT be resurrected.
func (d *DB) PutTurnContext(turnID, folder, topic, chatJID, trigger, returnTo string) (bool, error) {
	return d.OpenTurnContext(turnID, folder, topic, chatJID, trigger, returnTo, nil)
}

// TurnContext is a turn's bound run-start context.
type TurnContext = store.TurnContext

// GetTurnContext recovers a turn's context by turn_id.
func (d *DB) GetTurnContext(turnID string) (TurnContext, bool) {
	return d.TurnContextOf(turnID)
}

// chatsOwnedBy lists the chats a finished run owed something to: primary plus
// every chat of a turn recorded against runID, deduplicated. The presence
// clear and the failure notice both read it and must agree.
func (d *DB) chatsOwnedBy(primary, runID string) []string {
	jids := []string{primary}
	if runID == "" {
		return jids
	}
	for _, jid := range d.TypingJIDsForRun(runID) {
		if jid != "" && !slices.Contains(jids, jid) {
			jids = append(jids, jid)
		}
	}
	return jids
}

// LastHumanMessage answers a chat's newest row a person wrote, and whether
// there is one.
func (d *DB) LastHumanMessage(jid string) (core.Message, bool, error) {
	return d.Store.LastHumanMessage(context.Background(), jid)
}

// LastBotMessage answers a chat's newest agent reply, and whether there is one.
func (d *DB) LastBotMessage(jid string) (core.Message, bool, error) {
	return d.Store.LastBotMessage(context.Background(), jid)
}

// TurnResultRecorded reports whether submit_turn already recorded an outcome
// for (folder, turn_id), so the run-response backstop lets submit_turn's value
// win. A FAILED read answers false and says so: both consumers act on a false.
func (d *DB) TurnResultRecorded(folder, turnID string) bool {
	recorded, err := d.Store.TurnResultRecorded(folder, turnID)
	if err != nil {
		slog.Error("turn result lookup", "folder", folder, "turn_id", turnID, "err", err)
		return false
	}
	return recorded
}

// PutSession persists the session_id runed produced for (folder, topic).
func (d *DB) PutSession(folder, topic, sessionID string) error {
	return d.SetSession(folder, topic, sessionID)
}

// SessionID returns the persisted session id for (folder, topic).
func (d *DB) SessionID(folder, topic string) string {
	id, _ := d.GetSession(folder, topic)
	return id
}

// LatestSource returns the adapter that delivered the newest real inbound row
// on a chat, so the Deliverer routes an outbound back the way it came; empty
// when the chat has no sourced inbound.
func (d *DB) LatestSource(jid string) string {
	return d.Store.LatestSource(context.Background(), jid)
}

// OpenOver serves routd from a handle the caller owns and has made the entities
// on; there is no chain to run.
func OpenOver(obj objstore.Store) *DB {
	return &DB{Store: store.NewOver(obj)}
}
