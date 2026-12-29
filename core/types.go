package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kronael/arizuko/types"
)

// Cross-boundary identity types live in the top-level types/ package
// (types.UserSub / Folder / Tier / Scope) — see auth/README.md.

type Message struct {
	StatusPhase    string
	StatusRevision int
	StatusSendKey  string
	ID             string
	ChatJID        string
	Sender         string
	Name           string
	Content        string
	Timestamp      time.Time
	FromMe         bool
	BotMsg         bool
	ForwardedFrom  string
	ReplyToID      string
	ReplyToText    string
	ReplyToSender  string
	ReplyToThread  string // the parent's thread, or RootThread, when the reply was posted on another surface
	PlatformID     string // platform-native message ID (Slack TS, Telegram msg_id, etc.) for outbound messages
	Topic          string
	Title          string
	RoutedTo       string
	Verb           string // event type: "message" (default), "join", "edit", "delete", etc.
	Attachments    string // JSON-encoded []chanlib.InboundAttachment
	Source         string // adapter name that handled this row (inbound: receiver; outbound: deliverer)
	Errored        bool   // set when a previous agent run failed on this message; re-fed tagged for retry
	TurnID         string // for outbound: the inbound message id that triggered the run; for inbound: empty
	ChatName       string // human-readable channel/group name set by the adapter (e.g. "#general", "My Group")
	LinkContext    string // route-token context snapshotted at ingest (ROUTING.md); rendered as <link-context> in the prompt
	Hops           int    // agent turns between this row and the last person or external input; 0 for a person, a channel or a scheduled task
}

// RootThread is the ReplyToThread of a parent on the channel root.
const RootThread = "root"

// AddressesBot reports whether the bot wrote the message or it mentions the bot.
func (m Message) AddressesBot() bool { return m.BotMsg || m.Verb == "mention" }

// Message status values for the poll-based outbound delivery path.
//
// They are not a FIELD of a message. Delivery state is mutable and a message is
// history, so the status and the attempt count live in their own entity keyed by
// the status — and 'sent' is the ABSENCE of an item there, because 98.4% of the
// rows on krons are sent and an index holding all of them never sheds one
// (objstore/README.md).
//
// 'failed' IS the dead-letter state: the message keeps its content and no sweep
// sends it again. The attempt count tells the two dead-letter causes apart —
// absent means the platform refused the message permanently, the cap means the
// retries ran out.
const (
	MessageStatusSent    = "sent"
	MessageStatusPending = "pending"
	MessageStatusFailed  = "failed"
)

const DefaultProduct = "assistant"

// IsolatedSenderPrefix marks a message produced by an isolated scheduled run, which
// gets its own one-off container and session precisely so a folder's crons never
// enter the conversation the people in that chat are having (BUGS L54). Declared ONCE
// here because two readers test it: routd's dispatch and the ambient-window SQL.
const IsolatedSenderPrefix = "timed-isolated:"

const CheckpointPrefix = "checkpoint:"

// IsIsolatedSender reports whether a sender or trigger names an isolated run.
func IsIsolatedSender(s string) bool { return strings.HasPrefix(s, IsolatedSenderPrefix) }

// ScheduledSender is the sender of a group-context scheduled task's prompt row.
const ScheduledSender = "timed"

// IsScheduledSender reports whether a sender is a scheduled task's prompt, in
// either context mode.
func IsScheduledSender(s string) bool { return s == ScheduledSender || IsIsolatedSender(s) }

type Group struct {
	Folder  string
	AddedAt time.Time
	Config  GroupConfig
	Product string
	Harness json.RawMessage `json:"harness,omitempty"`
	Agent   string          `json:"agent"`

	// Open, ObserveWindowMessages and ObserveWindowChars are read-only
	// projections of the `config` column. They
	// exist so ONE read answers the whole group settings page instead of the
	// page reaching into another daemon's DB for them (dashd/README.md).
	//
	// Safe as read-only because Store.PutGroupRow writes `container_config`,
	// `product` and `updated_at` and never `config` — so a round-trip through
	// this struct cannot clobber them. Their own setters (SetGroupOpen,
	// SetGroupObserveWindow) remain the only writers.
	//
	// Defaults match the accessors they replace: a group with no `open` key is
	// OPEN, and an unset window is -1 (no per-group cap), not 0 (a cap of
	// nothing).
	Open                  bool `json:"open"`
	ObserveWindowMessages int  `json:"observe_window_messages"`
	ObserveWindowChars    int  `json:"observe_window_chars"`
}

type GroupConfig struct {
	Mounts []Mount
}

type Mount = types.Mount

type Route struct {
	ID                    int64  `json:"id"`
	Seq                   int    `json:"seq"`
	Match                 string `json:"match"`
	Target                string `json:"target"`
	ObserveWindowMessages int    `json:"observe_window_messages,omitempty"`
	ObserveWindowChars    int    `json:"observe_window_chars,omitempty"`
}

// TopicLineage is the per-topic state introduced by ROUTING.md. ParentTopic is *string
// so "fork from main" is distinguishable from "no parent". Empty ObservedCursor means
// no cursor recorded yet. All timestamps are core.TSLayout UTC.
type TopicLineage struct {
	Folder         string
	Topic          string
	ParentTopic    *string
	ForkedAt       string
	ObservedCursor string
}

// RouteTarget holds the parsed route URI.
type RouteTarget struct {
	Folder   string
	Topic    string
	HasTopic bool
	Mode     string
}

func ParseRouteTarget(s string) RouteTarget {
	u, err := url.Parse(s)
	if err != nil || u.IsAbs() || u.Host != "" || u.Path == "" || u.ForceQuery {
		return RouteTarget{}
	}
	return RouteTarget{Folder: u.Path, Topic: u.Fragment, HasTopic: strings.Contains(s, "#"), Mode: u.RawQuery}
}

func (rt RouteTarget) String() string {
	u := url.URL{Path: rt.Folder, RawQuery: rt.Mode, Fragment: rt.Topic}
	text := u.String()
	if rt.HasTopic && rt.Topic == "" {
		text += "#"
	}
	return text
}

func JidRoom(jid string) string {
	if _, after, ok := strings.Cut(jid, ":"); ok {
		return after
	}
	return jid
}

const (
	TaskActive    = "active"
	TaskPaused    = "paused"
	TaskCompleted = "completed"
	TaskError     = "error"
)

type Task struct {
	ID          string
	Owner       string
	ChatJID     string
	Prompt      string
	Cron        string // cron expr, interval ms, or empty for one-shot
	NextRun     *time.Time
	Status      string // TaskActive | TaskPaused | TaskCompleted | TaskError
	Created     time.Time
	ContextMode string // "group" | "isolated"; default "group"
	// Command is run in the folder's sandbox before the prompt. The agent runs
	// only when its output or exit code differs from the last run.
	Command string
	// CommandSeen is the exit code and output digest of the last run whose change
	// the agent has dealt with.
	CommandSeen string `json:",omitempty"`

	// LastQueued is the oldest fire with no end yet, or the last one; LastEnded,
	// LastStatus and LastError are the last run that ended.
	LastQueued time.Time `json:",omitzero"`
	LastEnded  time.Time `json:",omitzero"`
	LastStatus string    `json:",omitempty"`
	LastError  string    `json:",omitempty"`
}

// ScheduledTurnID is the message id, and so the turn id, of one run of a task.
func ScheduledTurnID(taskID string, due time.Time) string {
	return schedMsgPrefix + taskID + "@" + due.UTC().Format(time.RFC3339)
}

// ScheduledTaskID answers the task a turn id names, or "" for another turn.
func ScheduledTaskID(turnID string) string {
	rest, ok := strings.CutPrefix(turnID, schedMsgPrefix)
	at := strings.LastIndexByte(rest, '@')
	if !ok || at < 0 {
		return ""
	}
	return rest[:at]
}

// PanePrompt is one suggested-prompt button (title shown on the button,
// message sent as user input on click). chanreg.HTTPChannel stages them
// through the adapter's POST /v1/pane/prompts; slakd serves it, others 404.
type PanePrompt struct {
	Title   string `json:"title"`
	Message string `json:"message"`
}

// SessionRecord is one entry of a folder's run history, as routd federates it
// from runed's GET /v1/spawn_sessions/recent and as store reads its own
// session_log.
//
// ID IS A STRING because runed's is: the row's identity there is its sort key,
// the instant it started plus a suffix, and a generated sequence is what no
// document store has (objstore/README.md). The same move made audit.Row.ID a
// string for the same reason.
type SessionRecord struct {
	ID        string
	Folder    string
	SessionID string
	StartedAt time.Time
	EndedAt   *time.Time
	Result    string
	Error     string
	MsgCount  int
}

// GenHexToken returns a 256-bit hex-encoded random token.
func GenHexToken() string {
	var b [32]byte
	// rand.Read always fills b and returns a nil error.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

var instanceNameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,31}$`)

// SanitizeInstance rejects names unsafe for filesystem paths, docker
// container_name, and unquoted YAML scalars.
func SanitizeInstance(name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("instance name is empty")
	}
	if len(name) > 32 {
		return "", fmt.Errorf("instance name too long: %d chars (max 32)", len(name))
	}
	if !instanceNameRE.MatchString(name) {
		return "", fmt.Errorf("invalid instance name %q (allowed: [A-Za-z0-9_-], max 32, no leading '-')", name)
	}
	return name, nil
}

func MsgID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

// Prefixes of the ids routd gives a row it writes to start a turn.
const (
	RootMsgPrefix  = "root"
	NewMsgPrefix   = "cmd-new"
	TopicMsgPrefix = "topic"
	GroupMsgPrefix = "send" // a message to a group folder
	schedMsgPrefix = "sched-"
)

var routdMsgID = regexp.MustCompile(`^(?:` + schedMsgPrefix + `.+@|(?:` + RootMsgPrefix + `-.+|` + NewMsgPrefix + `|` + TopicMsgPrefix + `|` + GroupMsgPrefix + `)-\d{19}$)`)

// PlatformMsgID answers id when a chat platform can hold it, and "" for the id
// of a row routd wrote itself: no platform can quote that row or root a thread
// on it.
func PlatformMsgID(id string) string {
	if routdMsgID.MatchString(id) {
		return ""
	}
	return id
}

// NewSessionID mints a fresh session ID for a topic. It MUST be a UUID: the id names
// the agent's Claude Code transcript, and `claude --resume` accepts nothing else. A
// "sess-<nano>" placeholder made every forked topic start blind — routd copied the
// parent transcript to a filename the agent then refused to resume (2026-06-01 to
// 2026-08-20).
func NewSessionID() string {
	return uuid.New().String()
}

// ErrTopicExists signals a fork attempted to overwrite an existing
// (folder, topic) without force=true. ROUTING.md.
var ErrTopicExists = fmt.Errorf("topic exists")

// ACLRow is one grant in the unified ACL (auth/README.md). Effect is "allow"
// or "deny" (deny wins). Params/predicate are empty strings when absent.
type ACLRow struct {
	Principal string
	Action    string
	Scope     string
	Effect    string
	Params    string
	Predicate string
	GrantedBy string
	GrantedAt string
	// GrantOption is Postgres WITH GRANT OPTION (spec 5/33-paths-roles): when true the holder
	// may re-delegate this row (or a subset) onward. The delegation axis,
	// orthogonal to the action lattice's read/write coverage.
	GrantOption bool
}

func JidPlatform(jid string) string {
	if i := strings.IndexByte(jid, ':'); i > 0 {
		return jid[:i]
	}
	return ""
}
