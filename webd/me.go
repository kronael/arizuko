package main

import (
	"net/http"
	"strings"

	"github.com/kronael/arizuko/groupfolder"
)

// GET /me/chats/{folder...}/{topic}/sse is the one stream both the chat page
// and `arizuko talk` read.
func (s *server) handleMeSSE(w http.ResponseWriter, r *http.Request) {
	folder, topic := meFolderTopic(r)
	if folder == "" || topic == "" || !strings.HasSuffix(r.PathValue("folder"), "/sse") {
		http.NotFound(w, r)
		return
	}
	if !s.mayFolder(r, folder) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	s.serveTopicStream(w, r, groupfolder.WebJID(folder), topic,
		func() bool { return s.mayFolder(r, folder) })
}

// meFolderTopic extracts folder and topic from a path like
// /me/chats/{folder...}/{topic}/sse. The last segment before /sse is the topic;
// everything before it is the folder.
func meFolderTopic(r *http.Request) (folder, topic string) {
	raw := strings.TrimSuffix(strings.TrimPrefix(r.PathValue("folder"), "/"), "/sse")
	before, after, found := strings.CutLast(raw, "/")
	if !found {
		return "", ""
	}
	return before, after
}
