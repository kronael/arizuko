package routd

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/router"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"gopkg.in/yaml.v3"
)

func (l *Loop) buildBoundPrompt(folder, topic string, trigger, ambient []core.Message, saved, fresh bool) (string, string) {
	sysMsgs := l.db.FlushSysMsgs(folder)
	maxN, maxC := l.observeWindow(folder)

	var cursor string
	if line, ok := chats.TopicLineage(l.db.Store, folder, topic); ok {
		cursor = line.ObservedCursor
	}
	observed := ambient
	mark := ""
	if !saved {
		observed = l.db.ObservedSince(folder, cursor, maxN, maxC)
		if len(observed) > 0 {
			mark = core.TS(observed[len(observed)-1].Timestamp)
		}
		observed = dedupeObserved([][]core.Message{
			atOrBeforeCursor(ambient, cursor),
			observed,
		}, trigger)
	}
	if fresh && topic != "" && len(trigger) > 0 {
		history := l.threadHistory(topic, trigger[0], maxN, maxC)
		observed = dedupeObserved([][]core.Message{history, observed}, trigger)
	}

	envelope := `<topic name="` + topic + `" />` + "\n" + l.paneHints(trigger) + linkContextBlock(trigger)
	return sysMsgs +
		l.autocallsBlock(folder, topic) +
		l.personaBlock(folder) +
		envelope +
		router.FormatMessages(trigger, observed), mark
}

// atOrBeforeCursor picks the rows this dispatch consumes as context that the
// observed window cannot return: the window reads strictly after the bare
// instant cursor, and a source that stamps whole seconds lands a row at it.
// They are older than every row of the window, so they render first.
func atOrBeforeCursor(ambient []core.Message, cursor string) []core.Message {
	var out []core.Message
	for _, m := range ambient {
		if cursor != "" && m.Content != "" && core.TS(m.Timestamp) <= cursor {
			out = append(out, m)
		}
	}
	return out
}

// threadHistory is the first message of a platform thread and the newest rows
// before the trigger, inside the observe window. A topic whose first message is not
// stored has none: a route or a `#name` gave it.
func (l *Loop) threadHistory(topic string, trigger core.Message, maxN, maxC int) []core.Message {
	if maxN <= 0 || maxC <= 0 {
		return nil
	}
	starter, ok := messages.ThreadStarter(l.db.Store, trigger.ChatJID, topic)
	if !ok || starter.Content == "" || starter.ID == trigger.ID {
		return nil
	}
	rows, err := messages.ThreadAfter(l.db.Store, topic, starter)
	if err != nil {
		slog.Error("thread history unreadable", "chat_jid", trigger.ChatJID, "topic", topic, "err", err)
	}
	before := messages.MessageCursor(trigger)
	used := utf8.RuneCountInString(starter.Content)
	var kept []core.Message
	for _, m := range slices.Backward(rows) {
		if m.Content == "" || messages.MessageCursor(m) >= before {
			continue
		}
		used += utf8.RuneCountInString(m.Content)
		if len(kept)+1 >= maxN || used > maxC {
			break
		}
		kept = append(kept, m)
	}
	kept = append(kept, starter)
	slices.Reverse(kept)
	return kept
}

// dedupeObserved joins the groups and renders each message once, the turn's own
// messages only as the request (BUGS L521).
func dedupeObserved(groups [][]core.Message, trigger []core.Message) []core.Message {
	key := func(m core.Message) string { return m.ChatJID + "\n" + m.ID }
	seen := make(map[string]bool, len(trigger))
	for _, m := range trigger {
		seen[key(m)] = true
	}
	var out []core.Message
	for _, m := range slices.Concat(groups...) {
		if m.ID != "" && seen[key(m)] {
			continue
		}
		seen[key(m)] = true
		out = append(out, m)
	}
	return out
}

// paneHints emits <surface>slack-pane</surface> and an optional
// <pane-context jid="..."/> when the trigger originated in an open Slack
// assistant pane, keyed on the chat_jid's DM channel id.
func (l *Loop) paneHints(trigger []core.Message) string {
	if l.db == nil || len(trigger) == 0 {
		return ""
	}
	jid := trigger[0].ChatJID
	const prefix = "slack:"
	if !strings.HasPrefix(jid, prefix) {
		return ""
	}
	// jid shape: slack:<team>/<kind>/<id>
	parts := strings.SplitN(jid[len(prefix):], "/", 3)
	if len(parts) != 3 || parts[2] == "" {
		return ""
	}
	ctxJID, ok := l.db.PaneContextJID(parts[2])
	if !ok {
		return ""
	}
	out := "<surface>slack-pane</surface>\n"
	if ctxJID != "" {
		out += `<pane-context jid="` + ctxJID + `" />` + "\n"
	}
	return out
}

// linkContextBlock emits the issuer's per-link instructions a route token
// snapshotted at ingest (ROUTING.md context). Newest-wins: a batch on one
// JID may span tokens with different contexts.
func linkContextBlock(trigger []core.Message) string {
	for _, t := range slices.Backward(trigger) {
		if c := t.LinkContext; c != "" {
			return "<link-context>\n" + c + "\n</link-context>\n"
		}
	}
	return ""
}

var personaFrontmatterRE = regexp.MustCompile(`(?s)^---\s*\n(.*?)\n---\s*\n`)

type personaMetadata struct {
	Name    string `yaml:"name"`
	Summary string `yaml:"summary"`
	Voice   string `yaml:"voice"`
}

func readPersona(path string) personaMetadata {
	var meta personaMetadata
	data, err := os.ReadFile(path)
	if err != nil {
		return meta
	}
	fm := personaFrontmatterRE.FindSubmatch(data)
	if fm == nil || yaml.Unmarshal(fm[1], &meta) != nil {
		return personaMetadata{}
	}
	return meta
}

// personaBlock renders <groupsDir>/<folder>/PERSONA.md's frontmatter
// `summary`. Strict: a missing file, no frontmatter, or no `summary` returns
// "" — no fallback to body text.
func (l *Loop) personaBlock(folder string) string {
	if folder == "" || l.groupsDir == "" {
		return ""
	}
	meta := readPersona(filepath.Join(l.groupsDir, folder, "PERSONA.md"))
	if strings.TrimSpace(meta.Summary) == "" {
		return ""
	}
	name := meta.Name
	if name == "" {
		name = folder
	}
	return fmt.Sprintf("<persona name=%q>\n%s\n</persona>\n",
		name, strings.TrimSpace(meta.Summary))
}

// autocallCtx carries the facts an autocall resolves at prompt-build time,
// synchronously — no I/O.
type autocallCtx struct {
	Instance     string
	Folder       string
	SessionID    string
	ActiveTopics []string
	Now          time.Time
}

// autocallsBlock renders the <autocalls> block for (folder, topic).
func (l *Loop) autocallsBlock(folder, topic string) string {
	return renderAutocalls(autocallCtx{
		Instance:     l.instanceName,
		Folder:       folder,
		SessionID:    l.db.SessionID(folder, topic),
		ActiveTopics: l.q.ActiveTopicsOf(folder, topic),
		Now:          time.Now(),
	})
}

func renderAutocalls(ctx autocallCtx) string {
	var b strings.Builder
	b.WriteString("<autocalls>\n")
	for _, a := range []struct{ name, value string }{
		{"now", ctx.Now.UTC().Format(time.RFC3339)},
		{"instance", ctx.Instance},
		{"folder", ctx.Folder},
		{"session", ctx.SessionID[:min(len(ctx.SessionID), 8)]},
		{"active_topics", strings.Join(ctx.ActiveTopics, ", ")},
	} {
		if a.value == "" {
			continue
		}
		b.WriteString(a.name)
		b.WriteString(": ")
		b.WriteString(a.value)
		b.WriteByte('\n')
	}
	b.WriteString("</autocalls>\n")
	return b.String()
}

// observeWindow resolves the observed-context window for folder: cfg
// defaults, overridden by the group's stored window, then by the first route
// targeting the folder that carries an override.
func (l *Loop) observeWindow(folder string) (int, int) {
	maxN := l.observeMessages
	maxC := l.observeChars
	gn, gc, err := groups.GroupObserveWindow(l.db.Store, folder)
	if err != nil {
		slog.Error("observe window: the group's stored window is unreadable; using the instance defaults",
			"folder", folder, "err", err)
	}
	if gn >= 0 {
		maxN = gn
	}
	if gc >= 0 {
		maxC = gc
	}
	routes, _ := routes.RouteTable(l.db.Store)
	for _, r := range routes {
		if core.ParseRouteTarget(r.Target).Folder != folder {
			continue
		}
		if r.ObserveWindowMessages <= 0 && r.ObserveWindowChars <= 0 {
			continue
		}
		if r.ObserveWindowMessages > 0 {
			maxN = r.ObserveWindowMessages
		}
		if r.ObserveWindowChars > 0 {
			maxC = r.ObserveWindowChars
		}
		break // first route with an override wins
	}
	return maxN, maxC
}

// emitSystemEvents enqueues new_day / new_session system messages BEFORE the
// prompt is built, so FlushSysMsgs renders them this turn. new_day fires when
// the chat's cursor crossed midnight; new_session when no live session_id is
// recorded, carrying the prior session's tail. It reports whether the session is new.
func (l *Loop) emitSystemEvents(folder, topic, cur string) (fresh bool) {
	today := time.Now().Format("2006-01-02")

	if cur != "" {
		// The cursor is a message key, so the day is read off its lead.
		if t, ok := messages.CursorInstant(cur); ok &&
			t.Local().Format("2006-01-02") != today {
			_ = chats.EnqueueSystemMessage(l.db.Store, folder, "gateway", "new_day", fmt.Sprintf("Date changed to %s", today))
		}
	}

	if l.db.SessionID(folder, topic) != "" {
		return false
	}
	body := previousSessionXML(l.recentSessions(folder, 1))
	_ = chats.EnqueueSystemMessage(l.db.Store, folder, "gateway", "new_session", body)
	return true
}

// previousSessionXML renders the most recent session_log row as a
// <previous_session> tag; empty input → "".
func previousSessionXML(sessions []core.SessionRecord) string {
	if len(sessions) == 0 {
		return ""
	}
	s := sessions[0]
	result, ended := s.Result, ""
	if result == "" {
		result = "unknown"
	}
	if s.EndedAt != nil {
		ended = s.EndedAt.Format("2006-01-02T15:04:05Z07:00")
	}
	sid := s.SessionID
	if len(sid) > 8 {
		sid = sid[:8]
	}
	return fmt.Sprintf(
		`<previous_session id=%q started=%q ended=%q msgs="%d" result=%q/>`,
		sid, s.StartedAt.Format("2006-01-02T15:04:05Z07:00"), ended, s.MsgCount, result)
}
