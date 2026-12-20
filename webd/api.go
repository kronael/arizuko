package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	chanlib.WriteJSON(w, map[string]any{"data": groups, "has_more": false, "media": s.cfg.mediaEnabled, "media_max_bytes": s.cfg.mediaMaxBytes})
}

func (s *server) handleAPITopics(w http.ResponseWriter, r *http.Request) {
	topics, err := messages.Topics(s.stRoutd, folderParam(r), []string{auth.BareSub(userSub(r)), userSub(r)})
	writeTopics(w, topics, err)
}

// writeTopics is the one frame of a topic list, for the signed-in API and the
// guest door alike.
func writeTopics(w http.ResponseWriter, topics []messages.TopicSummary, err error) {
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
			out = append(out, topicOut{t.ID, personText(t.Preview), t.LastAt, t.MessageCount})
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

func (s *server) handleAPITyping(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusAccepted)
}

type sendBody struct {
	Content string `json:"content"`
	Topic   string `json:"topic"`
	files   []sentFile
}

type sentFile struct {
	name, mime string
	data       []byte
}

func (s *server) handleAPIMessagesPost(w http.ResponseWriter, r *http.Request) {
	folder := folderParam(r)
	kind := sendKind(r)
	if kind == "" {
		apiErr(w, 403, "cross_site", "Messages are sent from the chat page only.")
		return
	}
	if _, ok := groups.GroupByFolder(s.stRoutd, folder); !ok {
		apiErr(w, 404, "group_not_found", "There is no agent "+folder+".")
		return
	}
	var body sendBody
	var ok bool
	if kind == "json" {
		body, ok = readJSONSend(w, r)
	} else {
		body, ok = s.readMultipartSend(w, r)
	}
	if !ok {
		return
	}
	if strings.TrimSpace(body.Content) == "" && len(body.files) == 0 {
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
	content, atts, ids, held := s.attach(body)
	if !held {
		apiErr(w, 413, "too_large", "Too many files are held. Each is freed an hour after it was attached; try again later.")
		return
	}
	m, _, err := s.injectRouteMessage(jid, folder, content, topic, sender, senderName, "", "", atts)
	if err != nil {
		s.uploads.drop(ids)
		apiErr(w, 502, "router_unavailable", "Not sent. The router did not answer. Try again.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"id": m.ID, "topic": topic})
}

func readJSONSend(w http.ResponseWriter, r *http.Request) (sendBody, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	var body sendBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		readFailed(w, err)
		return body, false
	}
	return body, true
}

// readMultipartSend reads the content, topic and file parts as they arrive, so
// a file over the cap is refused before the rest of it is read.
func (s *server) readMultipartSend(w http.ResponseWriter, r *http.Request) (sendBody, bool) {
	var body sendBody
	if !s.cfg.mediaEnabled {
		apiErr(w, 415, "media_off", "This instance does not take attachments.")
		return body, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploads*s.cfg.mediaMaxBytes+maxFormBody)
	mr, err := r.MultipartReader()
	if err != nil {
		readFailed(w, err)
		return body, false
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return body, true
		}
		if err != nil {
			readFailed(w, err)
			return body, false
		}
		switch part.FormName() {
		case "content", "topic":
			v, err := io.ReadAll(io.LimitReader(part, maxFormBody+1))
			if err != nil || len(v) > maxFormBody {
				readFailed(w, err)
				return body, false
			}
			if part.FormName() == "content" {
				body.Content = string(v)
			} else {
				body.Topic = string(v)
			}
		case "file":
			if len(body.files) == maxUploads {
				apiErr(w, 400, "too_many_files", "Attach up to 5 files.")
				return body, false
			}
			name := part.FileName()
			if name == "" {
				name = "file"
			}
			data, err := io.ReadAll(io.LimitReader(part, s.cfg.mediaMaxBytes+1))
			if err != nil {
				readFailed(w, err)
				return body, false
			}
			if int64(len(data)) > s.cfg.mediaMaxBytes {
				_, _ = io.Copy(io.Discard, r.Body)
				apiErr(w, 413, "too_large", fmt.Sprintf("%s is larger than %d MB.", name, max(s.cfg.mediaMaxBytes>>20, 1)))
				return body, false
			}
			body.files = append(body.files, sentFile{name, fileMime(part.Header.Get("Content-Type")), data})
		}
	}
}

// readFailed answers a body that could not be read: too big, or not a message.
func readFailed(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) || err == nil {
		apiErr(w, 413, "too_large", "The message is too long.")
		return
	}
	apiErr(w, 400, "bad_request", "The message could not be read.")
}

func fileMime(header string) string {
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return "application/octet-stream"
	}
	return mediaType
}

// attach keeps each file for routd to fetch and names it in the content the
// way teled does: [Document: <name>] before any text. It keeps none unless all
// fit in two full sends of files; held is false then.
func (s *server) attach(body sendBody) (content string, atts []chanlib.InboundAttachment, ids []string, held bool) {
	if len(body.files) == 0 {
		return body.Content, nil, nil, true
	}
	var marks []string
	for _, f := range body.files {
		id, ok := s.uploads.put(f.name, f.mime, f.data, 2*maxUploads*s.cfg.mediaMaxBytes)
		if !ok {
			s.uploads.drop(ids)
			return "", nil, nil, false
		}
		ids = append(ids, id)
		atts = append(atts, chanlib.InboundAttachment{Mime: f.mime, Filename: f.name, URL: s.cfg.listenURL + "/files/" + id})
		marks = append(marks, "[Document: "+f.name+"]")
	}
	content = strings.Join(marks, " ")
	if strings.TrimSpace(body.Content) != "" {
		content += " " + body.Content
	}
	return content, atts, ids, true
}

// sendKind names how the chat page posted a message, "" if it did not. The
// page sends JSON, or multipart with files. A form post can cross sites
// without a preflight, so multipart also needs the browser's own word that the
// request came from this origin.
func sendKind(r *http.Request) string {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	site := r.Header.Get("Sec-Fetch-Site")
	switch {
	case err != nil:
		return ""
	case mediaType == "application/json" && (site == "" || site == "same-origin"):
		return "json"
	case mediaType == "multipart/form-data" && site == "same-origin":
		return "multipart"
	}
	return ""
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
