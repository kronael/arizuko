// Package turn is routd's turn engine: the per-folder scheduler, the turn
// state machine over store/turns, and the status line a turn shows in its chat.
// routd's dispatch drives it; the engine reaches back into routd only through
// Host.
package turn

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/objstore"
	"github.com/kronael/arizuko/store"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/feeds"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
	"github.com/kronael/arizuko/store/turns"
)

// Config sizes the engine.
type Config struct {
	// MaxConcurrent bounds the turns that run at once across all folders.
	MaxConcurrent int
}

// Host is what the engine needs from routd's dispatch.
type Host interface {
	// Channels delivers the status lines the engine publishes on its own.
	Channels() Channels
	// ProcessMessages runs one queued work key: a chat JID, or
	// DeferredWorkPrefix and a deferred turn's id.
	ProcessMessages(key string) error
	// StopModelProbe stops the run an interrupted turn left behind.
	StopModelProbe(tc turns.TurnContext) error
	// RetryOutbound re-sends one pending outbound row.
	RetryOutbound(now time.Time, p feeds.PendingMessage)
}

// Engine schedules turns per folder and topic, moves each turn through its
// states, and publishes its status line. A nil Host serves the status surface
// only: a routd Server without a Loop, which passes its Channels per call.
type Engine struct {
	st   *store.Store
	host Host

	progress    sync.Map
	mutedGroups []string

	// waiting is the chats whose typing is on while no run owns it: parked
	// behind another run, or refused Busy. Value is the presence that shows it.
	// A run's start hands it to the run; a cursor advance without a run clears it.
	waiting sync.Map

	mu            sync.Mutex
	groups        map[string]*groupState
	activeCount   int
	activeCron    int
	activeTopics  map[topicKey]string
	reservations  map[string]turnReservation
	pending       map[string]turnReservation
	maxConcurrent int
	waitingGroups []string
	shuttingDown  bool
	now           func() time.Time
}

// New builds an engine over st.
func New(cfg Config, st *store.Store, host Host) *Engine {
	return &Engine{
		st:            st,
		host:          host,
		groups:        make(map[string]*groupState),
		activeTopics:  make(map[topicKey]string),
		reservations:  make(map[string]turnReservation),
		pending:       make(map[string]turnReservation),
		maxConcurrent: cfg.MaxConcurrent,
		now:           time.Now,
	}
}

// SetHost replaces the host; a test swaps the processor of a built engine.
func (e *Engine) SetHost(h Host) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.host = h
}

// Now is the engine's clock.
func (e *Engine) Now() time.Time { return e.now() }

// SetClock pins the engine's clock; tests drive retry and probe times with it.
func (e *Engine) SetClock(now func() time.Time) { e.now = now }

// SetMutedGroups supplies SEND_DISABLED_GROUPS: a muted folder persists its
// outbound and delivers none of it.
func (e *Engine) SetMutedGroups(folders []string) { e.mutedGroups = folders }

// muted reports whether folder is in SEND_DISABLED_GROUPS.
func (e *Engine) muted(folder string) bool {
	for _, f := range e.mutedGroups {
		if strings.EqualFold(f, folder) {
			return true
		}
	}
	return false
}

// SendOutbound runs send unless folder is muted; a muted send succeeds with no
// platform id.
func (e *Engine) SendOutbound(folder string, send func() (string, error)) (string, error) {
	if e.muted(folder) {
		return "", nil
	}
	return send()
}

// GroupActive reports whether a run for the work key is in flight.
func (e *Engine) GroupActive(jid string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.getGroup(jid).active
}

// SetCandidate marks the work key as the one being processed; on clears its
// refused mark and its folder.
func (e *Engine) SetCandidate(jid string, on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.getGroup(jid)
	if on {
		s.refused, s.folder = false, ""
	}
	s.candidate = on
}

// SetFolder records the folder of the work key being processed, before its turn
// reads what can refuse it.
func (e *Engine) SetFolder(jid, folder string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.getGroup(jid).folder = folder
}

// MarkRefused marks the work key refused, so the next breaker wake retries it.
func (e *Engine) MarkRefused(jid, folder string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	group := e.getGroup(jid)
	group.refused, group.folder = true, folder
}

// Hold marks the work key refused under the breaker episode and reports
// whether that episode was already logged for it.
func (e *Engine) Hold(jid, folder, episode string) (logged bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	group := e.getGroup(jid)
	logged = group.heldEpisode == episode
	group.refused, group.heldEpisode, group.folder = true, episode, folder
	return logged
}

// ReservedTurn is the turn the work key holds a slot for; empty when none.
func (e *Engine) ReservedTurn(jid string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.reservations[jid].turnID
}

// Resume undoes Shutdown; tests stop the queue to drive dispatch by hand.
func (e *Engine) Resume() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.shuttingDown = false
}

// Busy reports whether any work key's run is in flight.
func (e *Engine) Busy() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, state := range e.groups {
		if state.active {
			return true
		}
	}
	return false
}

// GroupFlags is the scheduler's state for one work key.
type GroupFlags struct{ Active, Again, Refused, Candidate bool }

// Group answers the scheduler's state for a work key.
func (e *Engine) Group(jid string) GroupFlags {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.getGroup(jid)
	return GroupFlags{Active: s.active, Again: s.again, Refused: s.refused, Candidate: s.candidate}
}

// SetActive marks a work key's run in flight or finished, as the scheduler
// does around ProcessMessages; tests hold a key busy with it.
func (e *Engine) SetActive(jid string, on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.getGroup(jid).active = on
}

// Waiting lists the work keys queued for a free slot, in order.
func (e *Engine) Waiting() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.waitingGroups...)
}

// ExpireProgress makes the turn's next progress line due at once.
func (e *Engine) ExpireProgress(turnID string) {
	if value, ok := e.progress.Load(turnID); ok {
		value.(*turnProgress).lastPublished = time.Now().Add(-ProgressInterval)
		value.(*turnProgress).lastAttempt = time.Now().Add(-ProgressInterval)
	}
}

// CallbackClosed reports whether a turn's agent callbacks are closed: the turn
// waits for a retry, its run returned, or its attempt hit a provider failure.
func CallbackClosed(tc turns.TurnContext) bool {
	return tc.State == schema.TurnPendingRetry || tc.RunReturned || (tc.AttemptID != "" && tc.ProviderFailureAttempt == tc.AttemptID)
}

// turnLocks serializes progress, completion and nudge decisions per turn.
var turnLocks = struct {
	sync.Mutex
	entries map[string]*turnLock
}{entries: make(map[string]*turnLock)}

type turnLock struct {
	sync.Mutex
	refs int
}

// Lock takes the process-wide lock named key and returns its release. A turn
// id serializes that turn's status and completion; "\x00append:<jid>"
// serializes appends to one chat.
func Lock(key string) func() {
	turnLocks.Lock()
	lock := turnLocks.entries[key]
	if lock == nil {
		lock = &turnLock{}
		turnLocks.entries[key] = lock
	}
	lock.refs++
	turnLocks.Unlock()
	lock.Lock()
	return func() {
		turnLocks.Lock()
		lock.Unlock()
		lock.refs--
		if lock.refs == 0 {
			delete(turnLocks.entries, key)
		}
		turnLocks.Unlock()
	}
}

// AppendMessage appends one message row under its chat's append lock; routd is
// the only writer.
func AppendMessage(st *store.Store, m core.Message) error {
	unlock := Lock("\x00append:" + m.ChatJID)
	_, err := messages.AppendMessage(st, m)
	unlock()
	return err
}

// ReturnTarget redirects a turn's delivery to the delegation return address
// (the trigger batch's forwarded_from) when set.
func ReturnTarget(tc turns.TurnContext, jid string) string {
	if tc.ReturnTo != "" {
		return tc.ReturnTo
	}
	return jid
}

// MessageKeys answers the store keys of msgs, in order.
func MessageKeys(msgs []core.Message) ([]objstore.Key, error) {
	keys := make([]objstore.Key, 0, len(msgs))
	for _, message := range msgs {
		key, err := messages.MessageKey(message.ChatJID, core.TS(message.Timestamp), message.ID)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// JIDScheme is the platform prefix of jid, before the first ':'.
func JIDScheme(jid string) string {
	if s, _, ok := strings.Cut(jid, ":"); ok {
		return s
	}
	return ""
}

func agentCursor(st *store.Store, chatJID string) string {
	cur, err := chats.AgentCursor(st, chatJID)
	if err != nil {
		return ""
	}
	return cur
}

func groupExists(st *store.Store, folder string) bool {
	_, ok := groups.GroupByFolder(st, folder)
	return ok
}

func sessionOf(st *store.Store, folder, topic string) string {
	id, _ := chats.GetSession(st, folder, topic)
	return id
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
