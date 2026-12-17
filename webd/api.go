package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/groupfolder"
	"github.com/kronael/arizuko/store/groups"
	"github.com/kronael/arizuko/store/messages"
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
	topics, err := messages.Topics(s.stRoutd, folder, userSub(r))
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
	out := make([]topicOut, len(topics))
	for i, t := range topics {
		out[i] = topicOut{t.ID, t.Preview, t.LastAt, t.MessageCount}
	}
	chanlib.WriteJSON(w, map[string]any{"data": out, "has_more": false})
}

// messagesPage is one page of a conversation's history. The newest page
// carries the active progress rows; an older page, asked with before, does not.
const messagesPage = 50

func (s *server) handleAPIMessages(w http.ResponseWriter, r *http.Request) {
	folder := folderParam(r)
	topic := r.URL.Query().Get("topic")
	if len(topic) > maxTopicLen {
		apiErr(w, 400, "topic_too_long", "The conversation name is too long.")
		return
	}
	before := time.Now()
	older := false
	if bs := r.URL.Query().Get("before"); bs != "" {
		t, err := time.Parse(time.RFC3339Nano, bs)
		if err != nil {
			apiErr(w, 400, "bad_before", "before must be a created_at value.")
			return
		}
		before, older = t, true
	}
	jid := groupfolder.WebJID(folder)
	msgs, err := messages.MessagesByThread(s.stRoutd, jid, topic, before, messagesPage)
	if err != nil {
		apiErr(w, 500, "query_failed", "Could not read the messages. Try again.")
		return
	}
	hasMore := len(msgs) == messagesPage
	var active []core.Message
	if !older {
		if active, err = messages.ActiveProgress(s.stRoutd, jid, topic, ""); err != nil {
			apiErr(w, 500, "query_failed", "Could not read the messages. Try again.")
			return
		}
	}
	chanlib.WriteJSON(w, map[string]any{"data": messageFrames(mergeProgress(msgs, active)), "has_more": hasMore})
}

func (s *server) handleAPITyping(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleAPIMessagesPost(w http.ResponseWriter, r *http.Request) {
	folder := folderParam(r)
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
	if len(body.Topic) > maxTopicLen {
		apiErr(w, 400, "topic_too_long", "The conversation name is too long.")
		return
	}
	topic := body.Topic
	if topic == "" {
		topic = newTopicID()
	}
	jid := groupfolder.WebJID(folder)
	sender := userSub(r)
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
