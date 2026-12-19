package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kronael/arizuko/core"
)

type topicList struct {
	Data []struct {
		ID           string    `json:"id"`
		Preview      string    `json:"preview"`
		LastAt       time.Time `json:"last_at"`
		MessageCount int       `json:"message_count"`
	} `json:"data"`
	HasMore bool `json:"has_more"`
}

// An agent holding only the link lists every conversation on it, whoever wrote
// it, newest first, and a chat of another link stays out.
func TestGuestTopicsListEveryConversationOnTheLink(t *testing.T) {
	s, _, st := newTestServer(t)
	seedGroup(t, st, "atlas", "Atlas")
	token := seedChatToken(t, st, "atlas")
	now := time.Now()
	putRows(t, st,
		core.Message{ID: "a1", ChatJID: "web:atlas", Sender: "anon:aaaa", Content: "first topic", Timestamp: now.Add(-3 * time.Minute), Topic: "ta"},
		core.Message{ID: "a2", ChatJID: "web:atlas", BotMsg: true, Sender: "atlas", Content: "reply", Timestamp: now.Add(-2 * time.Minute), Topic: "ta"},
		core.Message{ID: "b1", ChatJID: "web:atlas", Sender: "anon:bbbb", Content: "second topic", Timestamp: now.Add(-time.Minute), Topic: "tb"},
		core.Message{ID: "c1", ChatJID: "web:elsewhere", Sender: "anon:cccc", Content: "not here", Timestamp: now, Topic: "tc"},
	)

	req := httptest.NewRequest("GET", "/chat/"+token+"/topics", nil)
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var got topicList
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Data) != 2 || got.Data[0].ID != "tb" || got.Data[1].ID != "ta" {
		t.Fatalf("topics = %+v, want tb then ta", got.Data)
	}
	if got.Data[1].Preview != "first topic" || got.Data[1].MessageCount != 2 || got.HasMore {
		t.Errorf("ta = %+v has_more=%v", got.Data[1], got.HasMore)
	}
}

func TestGuestTopicsOfAnUnknownLinkIs404(t *testing.T) {
	s, _, _ := newTestServer(t)
	w := getAs(t, s, "", "/chat/nope/topics")
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

// The list counts against the anonymous shield like every other guest read.
func TestGuestTopicsCountAgainstTheAnonShield(t *testing.T) {
	srv, tok := shieldServer(t, 1, nil)
	get := func() int {
		req, _ := http.NewRequest("GET", srv.URL+"/chat/"+tok+"/topics", nil)
		req.Header.Set("X-Forwarded-For", "7.7.7.7")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := get(); c != 200 {
		t.Fatalf("first = %d, want 200", c)
	}
	if c := get(); c != http.StatusTooManyRequests {
		t.Errorf("second = %d, want 429", c)
	}
}
