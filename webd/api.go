package main

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/schema"
)

func newTopicID() string {
	return "t" + uuid.NewString()
}

func apiErr(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "message": message})
}

func (s *server) handleAPIGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.groupList(s.folderFilter(r))
	if err != nil {
		apiErr(w, 500, "query_failed", "Could not read the agents. Try again.")
		return
	}
	chanlib.WriteJSON(w, map[string]any{"data": groups, "has_more": false})
}

func (s *server) handleAPITopics(w http.ResponseWriter, r *http.Request) {
	folder := folderParam(r)
	topics, err := messages.Topics(s.stRoutd, folder, []string{auth.BareSub(userSub(r)), userSub(r)})
	if err != nil {
		apiErr(w, 500, "query_failed", "Could not read the conversations. Try again.")
		return
	}
	type topicOut struct {
		ID           string    `json:"id"`
		Preview      string    `json:"preview"`
		LastAt       time.Time `json:"last_at"`
		MessageCount int       `json:"message_count"`
	}
	out := make([]topicOut, 0, len(topics))
	for _, t := range topics {
		if validTopic(t.ID) {
			out = append(out, topicOut{t.ID, t.Preview, t.LastAt, t.MessageCount})
		}
	}
	chanlib.WriteJSON(w, map[string]any{"data": out, "has_more": false})
}

// messagesPage is one page of a conversation's history. The newest page
// carries the active progress rows; an older page, asked with before, carries
// the failure notices inside its window.
const messagesPage = 50

func (s *server) historyPage(jid, topic, cursor string, before time.Time, limit int) ([]frame, bool, error) {
	older := !before.IsZero()
	var msgs []core.Message
	var err error
	switch {
	case cursor != "":
		msgs, err = messages.MessagesByThreadCursor(s.stRoutd, jid, topic, cursor, limit)
	case older:
		msgs, err = messages.MessagesByThread(s.stRoutd, jid, topic, before, limit)
	default:
		msgs, err = messages.MessagesByThread(s.stRoutd, jid, topic, time.Now(), limit)
	}
	if err != nil {
		return nil, false, err
	}
	hasMore := len(msgs) == limit
	active, err := messages.ActiveProgress(s.stRoutd, jid, topic, "")
	if err != nil {
		return nil, false, err
	}
	var from time.Time
	if hasMore {
		from = msgs[len(msgs)-1].Timestamp
	}
	active = slices.DeleteFunc(active, func(m core.Message) bool {
		if m.Timestamp.Before(from) {
			return true
		}
		return older && (m.StatusPhase != "final" || !m.Timestamp.Before(before))
	})
	return messageFrames(mergeProgress(msgs, active)), hasMore, nil
}

func pageCursor(r *http.Request) (cursor string, before time.Time, err error) {
	bs := r.URL.Query().Get("before")
	if bs == "" {
		return "", time.Time{}, nil
	}
	before, err = time.Parse(time.RFC3339Nano, bs)
	if err != nil {
		return "", time.Time{}, err
	}
	if id := r.URL.Query().Get("before_id"); id != "" {
		return schema.MsgStamp(core.TS(before), id), before, nil
	}
	return "", before, nil
}

func (s *server) handleAPIMessages(w http.ResponseWriter, r *http.Request) {
	folder := folderParam(r)
	topic := r.URL.Query().Get("topic")
	if !validTopic(topic) {
		apiErr(w, 400, "bad_topic", "The conversation name is not valid.")
		return
	}
	cursor, before, err := pageCursor(r)
	if err != nil {
		apiErr(w, 400, "bad_before", "before must be a created_at value.")
		return
	}
	frames, hasMore, err := s.historyPage(groupfolder.WebJID(folder), topic, cursor, before, messagesPage)
	if err != nil {
		apiErr(w, 500, "query_failed", "Could not read the messages. Try again.")
		return
	}
	chanlib.WriteJSON(w, map[string]any{"data": frames, "has_more": hasMore})
}

func validTopic(topic string) bool {
	return len(topic) <= maxTopicLen && !strings.Contains(topic, "/") && topic != "." && topic != ".."
}

func (s *server) handleAPITyping(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleAPIMessagesPost(w http.ResponseWriter, r *http.Request) {
	folder := folderParam(r)
	if !sameOriginJSON(r) {
		apiErr(w, 403, "cross_site", "Messages are sent from the chat page only.")
		return
	}
	if _, ok := groups.GroupByFolder(s.stRoutd, folder); !ok {
		apiErr(w, 404, "group_not_found", "There is no agent "+folder+".")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	var body struct {
		Content string `json:"content"`
		Topic   string `json:"topic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			apiErr(w, 413, "too_large", "The message is too long.")
			return
		}
		apiErr(w, 400, "bad_request", "The message could not be read.")
		return
	}
	if strings.TrimSpace(body.Content) == "" {
		apiErr(w, 400, "content_required", "Write a message first.")
		return
	}
	if !validTopic(body.Topic) {
		apiErr(w, 400, "bad_topic", "The conversation name is not valid.")
		return
	}
	topic := body.Topic
	if topic == "" {
		topic = newTopicID()
	}
	jid := groupfolder.WebJID(folder)
	sender := auth.BareSub(userSub(r))
	senderName := userName(r)
	if sender == "" {
		sender = "operator"
		senderName = "Operator"
	}
	m, _, err := s.injectRouteMessage(jid, folder, body.Content, topic, sender, senderName, "", "")
	if err != nil {
		apiErr(w, 502, "router_unavailable", "Not sent. The router did not answer. Try again.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"id": m.ID, "topic": topic})
}

func sameOriginJSON(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "" || site == "same-origin"
}

type groupOut struct {
	Folder string `json:"folder"`
}

func (s *server) groupList(may func(string) bool) ([]groupOut, error) {
	groups, err := groups.GroupFolders(s.stRoutd, 0)
	if err != nil {
		return nil, err
	}
	out := make([]groupOut, 0, len(groups))
	for _, folder := range groups {
		if may(folder) {
			out = append(out, groupOut{Folder: folder})
		}
	}
	return out, nil
}
