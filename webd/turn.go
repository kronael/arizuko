package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
	"github.com/kronael/arizuko/store/turns"
)

type frame struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Sender    string `json:"sender"`
	By        string `json:"by,omitempty"`
	Content   string `json:"content"`
	HTML      string `json:"html,omitempty"`
	Kind      string `json:"kind"`
	Phase     string `json:"phase,omitempty"`
	TurnID    string `json:"turn_id"`
	CreatedAt string `json:"created_at"`
}

const verbStatus = "status"

func frameKind(m core.Message) string {
	if m.Verb == verbStatus {
		return "status"
	}
	return "message"
}

// routdMarkup is what routd's enrichment appends to a stored message: one
// <attachment .../> line per file. It is for the agent; the person's own
// message ends at the first one.
var routdMarkup = regexp.MustCompile(`(?s)\s<attachment .*$`)

func personText(content string) string {
	return routdMarkup.ReplaceAllString(content, "")
}

// frameOf is the one builder of the wire shape of a message: SSE frames,
// history rows and progress frames all come from it.
func frameOf(m core.Message) frame {
	f := frame{
		ID:        m.ID,
		Role:      messageRole(m),
		Sender:    m.Name,
		Content:   m.Content,
		Kind:      frameKind(m),
		TurnID:    m.TurnID,
		CreatedAt: m.Timestamp.Format(time.RFC3339Nano),
	}
	if !m.BotMsg && m.Sender != "" {
		f.By = senderKey(m.Sender)
	}
	if !m.BotMsg && f.Kind == "message" {
		f.Content = personText(m.Content)
	}
	switch {
	case f.Kind == "status":
		f.Phase = m.StatusPhase
		if m.PlatformID != "" {
			f.ID = m.PlatformID
		}
	case m.BotMsg:
		f.HTML = renderMarkdown(m.Content)
	}
	return f
}

func messageFrames(msgs []core.Message) []frame {
	out := make([]frame, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, frameOf(m))
	}
	return out
}

func mergeProgress(msgs, active []core.Message) []core.Message {
	all := append(append([]core.Message{}, msgs...), active...)
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Timestamp.Equal(all[j].Timestamp) {
			return all[i].ID < all[j].ID
		}
		return all[i].Timestamp.Before(all[j].Timestamp)
	})
	return all
}

func bufferedProgress(ch <-chan string, active []frame) ([]string, []frame) {
	var queued []string
	for {
		select {
		case msg, ok := <-ch:
			if !ok {
				return queued, active
			}
			queued = append(queued, msg)
			event, data := splitSSEFrame(msg)
			if event != "delete" {
				continue
			}
			var p struct {
				ID     string `json:"id"`
				TurnID string `json:"turn_id"`
			}
			if json.Unmarshal([]byte(data), &p) != nil {
				continue
			}
			kept := active[:0]
			for _, f := range active {
				if f.ID != p.ID || f.TurnID != p.TurnID {
					kept = append(kept, f)
				}
			}
			active = kept
		default:
			return queued, active
		}
	}
}

func progressEvent(frames []frame) string {
	data, _ := json.Marshal(map[string]any{"frames": frames})
	return "event: progress\ndata: " + string(data) + "\n\n"
}

func (s *server) currentProgress(chatJID, topic, turnID string, frames []frame) ([]frame, error) {
	rows, err := messages.ActiveProgress(s.stRoutd, chatJID, topic, turnID)
	if err != nil {
		return nil, err
	}
	current := make(map[string]frame)
	for _, f := range messageFrames(rows) {
		current[f.ID] = f
	}
	kept := frames[:0]
	for _, f := range frames {
		if latest, ok := current[f.ID]; ok {
			kept = append(kept, latest)
		}
	}
	return kept, nil
}

func (s *server) activeProgressEvent(chatJID, topic, msg string) bool {
	event, payload := splitSSEFrame(msg)
	if event != "message" && event != "status" {
		return true
	}
	var p struct {
		ID     string `json:"id"`
		TurnID string `json:"turn_id"`
		Kind   string `json:"kind"`
	}
	if json.Unmarshal([]byte(payload), &p) != nil {
		return false
	}
	if p.Kind != "status" && event != "status" {
		return true
	}
	rows, err := messages.ActiveProgress(s.stRoutd, chatJID, topic, p.TurnID)
	if err != nil {
		slog.Error("live progress query", "err", err)
		return false
	}
	for _, f := range messageFrames(rows) {
		if f.ID == p.ID && f.TurnID == p.TurnID {
			return true
		}
	}
	return false
}

// serveTopicStream is the live stream of one (chat, topic): rows missed since
// Last-Event-Id, the active progress rows, then the hub's frames through the
// progress filter. Both the route-token and the signed-in streams run it.
func (s *server) serveTopicStream(w http.ResponseWriter, r *http.Request, chatJID, topic string) {
	if !s.hub.canSubscribe() {
		http.Error(w, "too many subscriptions", http.StatusServiceUnavailable)
		return
	}
	ch, unsub := s.hub.subscribe(chatJID, topic)
	defer unsub()
	sseHeaders(w)
	flusher, _ := w.(http.Flusher)
	// messages lives in routd.db (stRoutd) — split ownership
	if lastID := r.Header.Get("Last-Event-Id"); lastID != "" {
		if t, ok := messages.MessageTimestampByID(s.stRoutd, lastID, chatJID); ok {
			msgs, _ := messages.MessagesSinceTopic(s.stRoutd, chatJID, topic, t, 50)
			for _, f := range messageFrames(msgs) {
				data, _ := json.Marshal(f)
				if writeSSE(w, flusher, "event: message\ndata: "+string(data)+"\n\n") != nil {
					return
				}
			}
		}
	}

	active, err := messages.ActiveProgress(s.stRoutd, chatJID, topic, "")
	if err != nil {
		return
	}
	queued, frames := bufferedProgress(ch, messageFrames(active))
	frames, err = s.currentProgress(chatJID, topic, "", frames)
	if err != nil {
		slog.Error("topic SSE: recheck progress", "err", err)
		return
	}
	if writeSSE(w, flusher, progressEvent(frames)) != nil {
		return
	}
	for _, msg := range queued {
		if s.activeProgressEvent(chatJID, topic, msg) && writeSSE(w, flusher, msg) != nil {
			return
		}
	}
	serveSSE(w, r, ch, func(msg string) bool { return s.activeProgressEvent(chatJID, topic, msg) })
}

func (s *server) authorizeTurn(w http.ResponseWriter, r *http.Request) (folder, chatJID, turnID string) {
	token := r.PathValue("token")
	turnID = r.PathValue("id")
	row, ok := routes.LookupRouteToken(s.stRoutd, token)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return "", "", ""
	}
	folder = row.Folder()
	if _, ok := messages.MessageTimestampByID(s.stRoutd, turnID, row.JID); !ok {
		http.Error(w, "turn not found", http.StatusNotFound)
		return "", "", ""
	}
	return folder, row.JID, turnID
}

func (s *server) handleTurnSnapshot(w http.ResponseWriter, r *http.Request) {
	folder, chatJID, turnID := s.authorizeTurn(w, r)
	if folder == "" {
		return
	}
	after := r.URL.Query().Get("after")
	msgs, err := messages.TurnFrames(s.stRoutd, chatJID, turnID, after, 200)
	if err != nil {
		slog.Error("turn frames query", "folder", folder, "turn", turnID, "err", err)
		chanlib.WriteErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	info, err := turns.GetTurnResult(s.stRoutd, folder, turnID)
	if err != nil {
		slog.Error("turn result query", "folder", folder, "turn", turnID, "err", err)
		chanlib.WriteErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	frames := messageFrames(msgs)
	last := ""
	if len(frames) > 0 {
		last = frames[len(frames)-1].ID
	}
	active, err := messages.ActiveProgress(s.stRoutd, chatJID, "", turnID)
	if err != nil {
		chanlib.WriteErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	frames = messageFrames(mergeProgress(msgs, active))
	chanlib.WriteJSON(w, map[string]any{
		"turn_id":       turnID,
		"status":        info.Status,
		"frames":        frames,
		"last_frame_id": last,
	})
}

func (s *server) handleTurnStatus(w http.ResponseWriter, r *http.Request) {
	folder, chatJID, turnID := s.authorizeTurn(w, r)
	if folder == "" {
		return
	}
	info, err := turns.GetTurnResult(s.stRoutd, folder, turnID)
	if err != nil {
		chanlib.WriteErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	msgs, err := messages.TurnFrames(s.stRoutd, chatJID, turnID, "", 200)
	if err != nil {
		chanlib.WriteErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	last := ""
	if n := len(msgs); n > 0 {
		last = msgs[n-1].ID
	}
	chanlib.WriteJSON(w, map[string]any{
		"turn_id":       turnID,
		"status":        info.Status,
		"frames_count":  len(msgs),
		"last_frame_id": last,
	})
}

func (s *server) handleTurnSSE(w http.ResponseWriter, r *http.Request) {
	folder, chatJID, turnID := s.authorizeTurn(w, r)
	if folder == "" {
		return
	}
	topic := messages.TopicByMessageID(s.stRoutd, turnID, chatJID)
	if topic == "" {
		http.Error(w, "turn topic missing", http.StatusInternalServerError)
		return
	}

	if !s.hub.canSubscribe() {
		http.Error(w, "too many subscriptions", http.StatusServiceUnavailable)
		return
	}

	ch, unsub := s.hub.subscribe(chatJID, topic)
	defer unsub()

	info, terr := turns.GetTurnResult(s.stRoutd, folder, turnID)
	if terr != nil {
		slog.Error("turn SSE: turn-result read failed", "folder", folder,
			"turn_id", turnID, "err", terr)
		info.Status = "error"
	}

	after := r.Header.Get("Last-Event-Id")
	msgs, err := messages.TurnFrames(s.stRoutd, chatJID, turnID, after, 200)
	if err != nil {
		slog.Error("turn SSE: replay query failed", "chat_jid", chatJID, "turn_id", turnID, "after", after, "err", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}

	sseHeaders(w)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	for {
		for _, m := range msgs {
			fr := messageFrames([]core.Message{m})[0]
			data, _ := json.Marshal(fr)
			if writeSSE(w, flusher, "id: "+fr.ID+"\nevent: "+fr.Kind+"\ndata: "+string(data)+"\n\n") != nil {
				return
			}
		}
		if len(msgs) < 200 {
			break
		}
		after = msgs[len(msgs)-1].ID
		msgs, err = messages.TurnFrames(s.stRoutd, chatJID, turnID, after, 200)
		if err != nil {
			slog.Error("turn SSE: replay query failed", "turn_id", turnID, "after", after, "err", err)
			return
		}
	}
	active, err := messages.ActiveProgress(s.stRoutd, chatJID, topic, turnID)
	if err != nil {
		slog.Error("turn SSE: active progress query", "err", err)
		return
	}
	queued, activeFrames := bufferedProgress(ch, messageFrames(active))
	activeFrames, err = s.currentProgress(chatJID, topic, turnID, activeFrames)
	if err != nil {
		slog.Error("turn SSE: recheck progress", "err", err)
		return
	}
	for _, fr := range activeFrames {
		data, _ := json.Marshal(fr)
		if writeSSE(w, flusher, "event: status\ndata: "+string(data)+"\n\n") != nil {
			return
		}
	}
	if writeSSE(w, flusher, progressEvent(activeFrames)) != nil {
		return
	}

	if terr != nil || info.Status != "pending" {
		payload, _ := json.Marshal(map[string]any{
			"turn_id": turnID,
			"status":  info.Status,
		})
		_ = writeSSE(w, flusher, "event: round_done\ndata: "+string(payload)+"\n\n")
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()

	for {
		if len(queued) > 0 {
			msg := queued[0]
			queued = queued[1:]
			if !s.writeTurnEvent(w, flusher, chatJID, turnID, msg) {
				return
			}
			continue
		}
		select {
		case msg, ok := <-ch:
			if !ok {
				return
			}
			if !s.writeTurnEvent(w, flusher, chatJID, turnID, msg) {
				return
			}
		case <-tick.C:
			if writeSSE(w, flusher, ": ping\n\n") != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func (s *server) writeTurnEvent(w http.ResponseWriter, flusher http.Flusher, chatJID, turnID, msg string) bool {
	event, payload := splitSSEFrame(msg)
	if event == "message" || event == "status" || event == "delete" || event == "round_done" {
		var p struct {
			ID     string `json:"id"`
			TurnID string `json:"turn_id"`
			Kind   string `json:"kind"`
		}
		if json.Unmarshal([]byte(payload), &p) != nil || p.TurnID != turnID {
			return true
		}
		if p.Kind == "status" || event == "status" {
			if !s.activeProgressEvent(chatJID, "", msg) {
				return true
			}
			msg = "event: status\ndata: " + payload + "\n\n"
		}
	}
	return writeSSE(w, flusher, msg) == nil && event != "round_done"
}

func writeSSE(w http.ResponseWriter, f http.Flusher, s string) error {
	if _, err := w.Write([]byte(s)); err != nil {
		return err
	}
	if f != nil {
		f.Flush()
	}
	return nil
}

func splitSSEFrame(frame string) (event, data string) {
	for line := range strings.SplitSeq(frame, "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
	}
	return event, data
}
