package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/obs"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/theme"
)

// route-token surface — webd/README.md. One handler set serves both /chat/<token>/
// (human chat widget + SSE) and /hook/<token> (webhook ingest). Both URLs accept
// any valid token regardless of kind; kind is metadata for the agent, not a URL
// access gate. All errors are 404 to avoid leaking which tokens exist.

var errRouteTokenRouter = fmt.Errorf("route-token: router unavailable")

// anonSender derives a stable "anon:<hex>" from the client IP. Same address the
// anon DoS shield keys on — one derivation (clientIP), two readers, so a
// visitor's identity and their rate bucket can never disagree.
func anonSender(r *http.Request) string {
	ip := clientIP(r)
	if ip == "" {
		ip = "unknown"
	}
	sum := sha256.Sum256([]byte(ip))
	return fmt.Sprintf("anon:%x", sum[:4])
}

func (s *server) guestSender(r *http.Request) (sender, name string) {
	if s.identified(r) {
		return auth.BareSub(userSub(r)), userName(r)
	}
	return anonSender(r), "Anonymous"
}

// lookupRouteToken fetches the row for token or writes 404 and returns ok=false.
//
// A token whose target folder no longer exists is refused HERE, at ingress. Let it
// through and routd's resolve finds no group, falls through to a route miss, and
// onbod files an admission row for a JID no human will ever redeem — the payload
// is lost in a queue instead of being rejected (BUGS L5). The caller still gets a
// plain 404; the operator gets the reason.
func (s *server) lookupRouteToken(w http.ResponseWriter, r *http.Request, token string) (routes.RouteToken, bool) {
	row, ok := s.routeTokenRow(r, token)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
	}
	return row, ok
}

// routeTokenRow is lookupRouteToken without the answer, for the page that
// words its own refusal.
func (s *server) routeTokenRow(r *http.Request, token string) (routes.RouteToken, bool) {
	row, ok := routes.LookupRouteToken(s.stRoutd, token)
	if !ok {
		slog.Warn("route token not found",
			"path", obs.LogPath(r.URL.Path), "token_hash", chanlib.ShortHash(token))
		return routes.RouteToken{}, false
	}
	if folder := row.Folder(); !s.groupExists(folder) {
		slog.Error("route token names a deleted folder; refusing at ingress",
			"path", obs.LogPath(r.URL.Path), "jid", row.JID, "folder", folder,
			"token_hash", chanlib.ShortHash(token))
		return routes.RouteToken{}, false
	}
	return row, true
}

// groupExists reports whether the folder still has a group row in routd.db.
func (s *server) groupExists(folder string) bool {
	_, ok := groups.GroupByFolder(s.stRoutd, folder)
	return ok
}

// GET /chat/<token>/  → the chat page, pinned to the token's agent.
// Hook tokens hitting /chat/ still serve the page (kind is metadata).
func (s *server) handleChatTokenRoot(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	row, ok := s.routeTokenRow(r, token)
	if !ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(theme.Page("This chat link is not valid", `<p>The link may have been replaced or switched off. Ask whoever sent it for a new one.</p>`)))
		return
	}
	folder := row.Folder()
	me := ""
	if s.identified(r) {
		sender, _ := s.guestSender(r)
		me = senderKey(sender)
	}
	s.writeChatPage(w, http.StatusOK, chatPage{
		Mode: "guest", Title: groupfolder.NameOf(folder), Folder: folder, Token: token,
		Me: me,
	})
}

// GET /chat/<token>/config — JSON bootstrap for the SDK.
func (s *server) handleChatTokenConfig(w http.ResponseWriter, r *http.Request) {
	row, ok := s.lookupRouteToken(w, r, r.PathValue("token"))
	if !ok {
		return
	}
	folder := row.Folder()
	token := r.PathValue("token")
	chanlib.WriteJSON(w, map[string]any{
		"token":  token,
		"folder": folder,
		"name":   groupfolder.NameOf(folder),
		"endpoints": map[string]string{
			"post":   "/chat/" + token,
			"stream": "/chat/" + token + "/{turn_id}/sse",
			"status": "/chat/" + token + "/{turn_id}/status",
		},
		"sdk": "/assets/arizuko-client.js",
	})
}

// guestHistoryPage is the most messages one history read returns (store ceiling).
const guestHistoryPage = 100

// GET /chat/<token>/<topic>/messages — prior messages for this token's JID
// and topic, oldest→newest, the last 100 (store ceiling) or, with before and
// before_id naming the oldest message held, the 100 before it. Powers
// the widget's history-on-open. Empty/unknown topic → empty list (not error).
func (s *server) handleChatTokenHistory(w http.ResponseWriter, r *http.Request) {
	row, ok := s.lookupRouteToken(w, r, r.PathValue("token"))
	if !ok {
		return
	}
	topic := r.PathValue("topic")
	if !validTopic(topic) {
		http.Error(w, "topic is not valid", http.StatusBadRequest)
		return
	}
	cursor, before, err := pageCursor(r)
	if err != nil {
		http.Error(w, "before must be a created_at value", http.StatusBadRequest)
		return
	}
	out := []frame{}
	if topic != "" {
		// messages lives in routd.db (stRoutd) — split ownership
		if out, _, err = s.historyPage(row.JID, topic, cursor, before, guestHistoryPage); err != nil {
			http.Error(w, "store failed", http.StatusInternalServerError)
			return
		}
	}
	chanlib.WriteJSON(w, out)
}

// GET /chat/<token>/topics — every conversation on this link, newest activity
// first, in the frame of the signed-in /api/groups/<f>/topics. Anyone holding
// the link sees all of them, as they already read any one by its topic.
func (s *server) handleChatTokenTopics(w http.ResponseWriter, r *http.Request) {
	row, ok := s.lookupRouteToken(w, r, r.PathValue("token"))
	if !ok {
		return
	}
	topics, err := messages.TopicsOf(s.stRoutd, row.JID, nil)
	writeTopics(w, topics, err)
}

// POST /chat/<token>  — append a user message, optionally stream the reply.
// Accept header drives response shape: text/event-stream → SSE,
// text/html → HTMX bubble, anything else → JSON.
func (s *server) handleChatTokenPost(w http.ResponseWriter, r *http.Request) {
	row, ok := s.lookupRouteToken(w, r, r.PathValue("token"))
	if !ok {
		return
	}
	folder := row.Folder()

	if !s.limiter.allow(row.JID) {
		slog.Warn("route-token rate limit", "folder", folder,
			"token_hash", chanlib.ShortHash(r.PathValue("token")))
		http.Error(w, `{"error":"rate limit exceeded"}`, http.StatusTooManyRequests)
		return
	}

	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType == "multipart/form-data" {
		apiErr(w, http.StatusUnsupportedMediaType, "media_off", "Guests cannot attach files.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	content, topic, err := parseChatBody(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if topic == "" {
		topic = newTopicID()
	}
	if !validTopic(topic) {
		http.Error(w, "topic is not valid", http.StatusBadRequest)
		return
	}

	sender, senderName := s.guestSender(r)

	wantSSE := strings.Contains(r.Header.Get("Accept"), "text/event-stream")
	wait := 0
	if !wantSSE {
		if n, err := strconv.Atoi(r.URL.Query().Get("wait")); err == nil {
			wait = min(max(n, 0), 120)
		}
	}

	var ch <-chan string
	var unsub func()
	if wantSSE || wait > 0 {
		// Key on the token's chat JID, not its target folder — they differ for
		// suffixed and hook: tokens, and the assistant frame arrives keyed on
		// the chat JID (BUGS L30).
		ch, unsub = s.hub.subscribe(row.JID, topic)
		defer unsub()
	}

	jid := row.JID
	m, userFrame, err := s.injectRouteMessage(jid, folder, content, topic, sender, senderName, r.PathValue("token"), row.Context, nil)
	if err != nil {
		http.Error(w, "router unavailable", http.StatusBadGateway)
		return
	}

	for range 40 {
		if _, stored := messages.MessageTimestampByID(s.stRoutd, m.ID, jid); stored {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	switch {
	case wantSSE:
		serveSSE(w, r, ch, s.keepalive, nil, func() bool {
			_, ok := s.routeTokenRow(r, r.PathValue("token"))
			return ok
		})
	default:
		resp := map[string]any{
			"user":    userFrame,
			"turn_id": m.ID,
			"topic":   topic,
			"status":  "pending",
		}
		if wait > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), time.Duration(wait)*time.Second)
			if a, ended := waitForAssistant(ctx, ch, m.ID); a != nil {
				resp["assistant"] = a
			} else if ended != "" {
				resp["status"] = ended
			}
			cancel()
		}
		chanlib.WriteJSON(w, resp)
	}
}

// POST /hook/<token>  — append the body verbatim as an inbound message.
// Fire-and-forget; no response channel. Returns 204.
func (s *server) handleHookTokenPost(w http.ResponseWriter, r *http.Request) {
	row, ok := s.lookupRouteToken(w, r, r.PathValue("token"))
	if !ok {
		return
	}
	if !s.limiter.allow(row.JID) {
		slog.Warn("hook rate limit", "folder", row.Folder(),
			"token_hash", chanlib.ShortHash(r.PathValue("token")))
		http.Error(w, `{"error":"rate limit exceeded"}`, http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}

	sender := hookSender(row)
	jid := row.JID
	folder := row.Folder()

	// routd is the sole message appender — no local PutMessage. rc.SendMessage
	// delivers to routd which persists + dispatches.
	ts := time.Now()
	id := core.MsgID("hook")
	slog.Info("hook inbound", "folder", folder, "sender", sender,
		"token_hash", chanlib.ShortHash(r.PathValue("token")), "bytes", len(body))

	if err := s.rc.SendMessage(chanlib.InboundMsg{
		ID:          id,
		ChatJID:     jid,
		Sender:      sender,
		SenderName:  sender,
		Content:     string(body),
		Timestamp:   ts.Unix(),
		IsGroup:     false,
		LinkContext: row.Context,
	}); err != nil {
		slog.Warn("hook router", "folder", folder, "err", err)
		http.Error(w, "router unavailable", http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// hookSender returns the source label of a hook: token, which becomes the
// inbound message's sender. The label is the first JID segment after the
// delivery folder (hook:<folder>/<source>[/<suffix>], webd/README.md), and the mint
// records that folder, so the label is read, not guessed.
//
// A token minted before the mint recorded the folder has nothing to strip. For
// those the last segment stays the label — the same answer this function gave
// for every token before the column existed. Returns "" for a web: token.
func hookSender(row routes.RouteToken) string {
	rest, ok := strings.CutPrefix(row.JID, "hook:")
	if !ok {
		return ""
	}
	if tail, ok := strings.CutPrefix(rest, row.TargetFolder+"/"); ok && row.TargetFolder != "" {
		source, _, _ := strings.Cut(tail, "/")
		return source
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-1]
}

func parseChatBody(r *http.Request) (content, topic string, err error) {
	ct := r.Header.Get("Content-Type")
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	if strings.TrimSpace(ct) == "application/json" {
		var body struct {
			Content string `json:"content"`
			Topic   string `json:"topic"`
		}
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			return "", "", fmt.Errorf("bad request")
		}
		content = strings.TrimSpace(body.Content)
		topic = strings.TrimSpace(body.Topic)
	} else {
		if r.ParseForm() != nil {
			return "", "", fmt.Errorf("bad request")
		}
		content = strings.TrimSpace(r.FormValue("content"))
		topic = strings.TrimSpace(r.FormValue("topic"))
	}
	if content == "" {
		return "", "", fmt.Errorf("content required")
	}
	return content, topic, nil
}

// injectRouteMessage is the shared writer for chat-token POSTs and for the MCP
// `send` tool on BOTH doors (the hook-token surface inlines its own simpler path:
// no topic, no SSE). routd is the sole message appender — no local PutMessage.
// rc.SendMessage delivers to routd which persists + dispatches. linkContext is the
// token row's context snapshotted here at ingest (webd/README.md context);
// "" for tokenless callers (panel, /me, /mcp) or a context-less token.
func (s *server) injectRouteMessage(jid, folder, content, topic, sender, senderName, token, linkContext string, atts []chanlib.InboundAttachment) (core.Message, frame, error) {
	m := core.Message{
		ID:        core.MsgID("msg"),
		ChatJID:   jid,
		Sender:    sender,
		Name:      senderName,
		Content:   content,
		Timestamp: time.Now(),
		Topic:     topic,
		Source:    "web",
	}
	// One injector, both doors (BUGS L139) — token empty means the caller had an
	// identity, so there is no token hash to log.
	attrs := []any{"folder", folder, "sender", sender, "topic", topic}
	if token != "" {
		attrs = append(attrs, "token_hash", chanlib.ShortHash(token))
	}
	slog.Info("webd inbound", attrs...)

	if err := s.rc.SendMessage(chanlib.InboundMsg{
		ID:          m.ID,
		ChatJID:     jid,
		Sender:      sender,
		SenderName:  senderName,
		Content:     content,
		Timestamp:   m.Timestamp.Unix(),
		Topic:       topic,
		IsGroup:     false,
		LinkContext: linkContext,
		Attachments: atts,
	}); err != nil {
		slog.Warn("route-token router", "folder", folder, "err", err)
		return core.Message{}, frame{}, errRouteTokenRouter
	}

	f := frameOf(m)
	payloadJSON, _ := json.Marshal(f)
	s.hub.publish(jid, topic, "message", string(payloadJSON))
	return m, f, nil
}

// GET /chat/stream?token=<t>&topic=<t>
// The token IS the credential (webd/README.md). The token ROW decides the chat JID and
// folder — a client param must never pick the subscription key (BUGS L30: a
// `group=` param chose the key, so a suffixed chat was unreachable and the caller
// could aim the subscription).
//
// A subscription is long-lived, so this surface asks for one thing its
// fire-and-forget siblings do not: the request must have come through proxyd. It
// used to ask indirectly, via proxyd's X-Folder stamp, but proxyd attached the
// bearer only on the AUTHENTICATED path, so on every real instance no anonymous
// visitor could satisfy it and the widget's live stream answered 403 to everyone
// (webd/README.md).
func (s *server) handleRouteTokenStream(w http.ResponseWriter, r *http.Request) {
	topic := r.URL.Query().Get("topic")
	if topic == "" {
		http.Error(w, "topic required", http.StatusBadRequest)
		return
	}
	if !validTopic(topic) {
		http.Error(w, "topic is not valid", http.StatusBadRequest)
		return
	}
	row, ok := s.lookupRouteToken(w, r, r.URL.Query().Get("token"))
	if !ok {
		return
	}
	if !s.transited(r) {
		slog.Warn("chat stream forbidden: no proxyd transit proof",
			"folder", row.Folder(),
			"token_hash", chanlib.ShortHash(r.URL.Query().Get("token")))
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	s.serveTopicStream(w, r, row.JID, topic, func() bool {
		_, ok := s.routeTokenRow(r, r.URL.Query().Get("token"))
		return ok
	})
}

// waitForAssistant returns the turn's answer or final notice. A turn that ends
// without one returns its status instead; both are empty when ctx ends first.
func waitForAssistant(ctx context.Context, ch <-chan string, turnID string) (answer map[string]any, ended string) {
	for {
		select {
		case frame, ok := <-ch:
			if !ok {
				return nil, ""
			}
			event, data, _ := strings.Cut(frame, "data: ")
			data, _, _ = strings.Cut(data, "\n")
			var m map[string]any
			if json.Unmarshal([]byte(data), &m) != nil {
				continue
			}
			if role, _ := m["role"].(string); role == "assistant" && m["turn_id"] == turnID && (m["kind"] != "status" || m["phase"] == "final") {
				return m, ""
			}
			// A checkpoint closes one run of the turn; the next run may answer.
			if status, _ := m["status"].(string); event == "event: round_done\n" && m["turn_id"] == turnID && status != "checkpoint" {
				return nil, status
			}
		case <-ctx.Done():
			return nil, ""
		}
	}
}

// chatCORS sets permissive CORS for /chat/* and /hook/* responses; the
// route token is the public credential (webd/README.md). Short-circuits OPTIONS.
func chatCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Accept, Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var htmlReplacer = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&#34;",
	"'", "&#39;",
	`\`, "&#92;",
)

// htmlEscape covers HTML, attribute, and JS-string-literal contexts.
func htmlEscape(s string) string { return htmlReplacer.Replace(s) }
