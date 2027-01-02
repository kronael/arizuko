package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/bwmarrin/discordgo"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/discd/discstore"
	"github.com/kronael/arizuko/objstore/dynstore/dyntest"
)

type catchUpRig struct {
	b *bot
	s *discordgo.Session

	mu        sync.Mutex
	delivered []string
	fetches   []string
}

func (r *catchUpRig) snapshot() (delivered, fetches []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.delivered...), append([]string(nil), r.fetches...)
}

// newCatchUpRig serves `page` for any channel-history request, answers a post
// as message `sent`, and records the ids routd accepts and the history queries
// discd made.
func newCatchUpRig(t *testing.T, page string) *catchUpRig {
	t.Helper()
	r := &catchUpRig{}
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/v1/messages") {
			var msg chanlib.InboundMsg
			if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
				t.Errorf("decode inbound: %v", err)
			}
			r.mu.Lock()
			r.delivered = append(r.delivered, msg.ID)
			r.mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(router.Close)
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"650","channel_id":"700","content":"bot"}`))
			return
		}
		r.mu.Lock()
		r.fetches = append(r.fetches, req.URL.Path+"?"+req.URL.RawQuery)
		r.mu.Unlock()
		_, _ = w.Write([]byte(page))
	}))
	t.Cleanup(discord.Close)
	t.Cleanup(mockDiscordEndpoints(discord.URL))
	r.s = newTestSession(t)
	addChannel(t, r.s, "500", discordgo.ChannelTypeGuildText)
	r.b = &bot{
		session: r.s,
		rc:      chanlib.NewRouterClient(router.URL),
		cursors: discstore.New(dyntest.Store(t, discstore.Entities...)),
	}
	return r
}

func liveMessage(id string) *discordgo.MessageCreate {
	return &discordgo.MessageCreate{Message: &discordgo.Message{
		ID: id, ChannelID: "500", GuildID: "g1", Content: "live " + id,
		Author: &discordgo.User{ID: "u1", Username: "alice"},
	}}
}

func guildCreate(lastMessageID string) *discordgo.GuildCreate {
	return &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: "g1", Channels: []*discordgo.Channel{
		{ID: "500", Type: discordgo.ChannelTypeGuildText, LastMessageID: lastMessageID},
	}}}
}

// The two messages posted while discd was down are newest-first in Discord's
// page; a new session delivers each once, oldest first, and a second connect
// with nothing new fetches nothing.
func TestCatchUp_DeliversMissedMessagesOnce(t *testing.T) {
	r := newCatchUpRig(t, `[
		{"id":"102","channel_id":"500","content":"second","timestamp":"2026-12-04T10:02:00Z","author":{"id":"u1","username":"alice"}},
		{"id":"101","channel_id":"500","content":"first","timestamp":"2026-12-04T10:01:00Z","author":{"id":"u1","username":"alice"}}
	]`)
	r.b.onMessage(r.s, liveMessage("100"))

	r.b.onGuildCreate(r.s, guildCreate("102"))
	delivered, fetches := r.snapshot()
	if strings.Join(delivered, ",") != "100,101,102" {
		t.Fatalf("delivered = %v, want 100,101,102", delivered)
	}
	if len(fetches) != 1 || !strings.Contains(fetches[0], "/channels/500/messages?") ||
		!strings.Contains(fetches[0], "after=100") || !strings.Contains(fetches[0], "limit=100") {
		t.Fatalf("fetches = %v, want one page after 100", fetches)
	}

	r.b.onGuildCreate(r.s, guildCreate("102"))
	delivered, fetches = r.snapshot()
	if len(delivered) != 3 || len(fetches) != 1 {
		t.Fatalf("second connect: delivered = %v, fetches = %v", delivered, fetches)
	}
}

// A channel discd never delivered from nor posted in has no cursor, so a connect replays none
// of its history.
func TestCatchUp_NoCursorReplaysNothing(t *testing.T) {
	r := newCatchUpRig(t, `[
		{"id":"101","channel_id":"500","content":"old","timestamp":"2026-12-04T10:01:00Z","author":{"id":"u1","username":"alice"}}
	]`)
	r.b.onGuildCreate(r.s, guildCreate("101"))
	r.b.onReady(r.s, &discordgo.Ready{})
	if delivered, fetches := r.snapshot(); len(delivered) != 0 || len(fetches) != 0 {
		t.Fatalf("delivered = %v, fetches = %v, want none", delivered, fetches)
	}
}

// A thread where only the bot has posted holds the cursor of its own message,
// so a person's reply while discd is down arrives on the next connect.
func TestCatchUp_FetchesThreadOnlyTheBotPostedIn(t *testing.T) {
	r := newCatchUpRig(t, `[
		{"id":"701","channel_id":"700","content":"while down","timestamp":"2026-12-04T10:01:00Z","author":{"id":"u1","username":"alice"}}
	]`)
	if err := r.s.State.ChannelAdd(&discordgo.Channel{
		ID: "700", GuildID: "g1", ParentID: "500", Type: discordgo.ChannelTypeGuildPublicThread,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.b.Send(chanlib.SendRequest{ChatJID: "discord:g1/500", ThreadID: "700", Content: "hello"}); err != nil {
		t.Fatal(err)
	}
	r.b.onGuildCreate(r.s, &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: "g1", Threads: []*discordgo.Channel{
		{ID: "700", ParentID: "500", Type: discordgo.ChannelTypeGuildPublicThread, LastMessageID: "701"},
	}}})
	delivered, fetches := r.snapshot()
	if strings.Join(delivered, ",") != "701" || len(fetches) != 1 ||
		!strings.Contains(fetches[0], "/channels/700/messages?") || !strings.Contains(fetches[0], "after=650") {
		t.Fatalf("delivered = %v, fetches = %v", delivered, fetches)
	}
}

// A bot account's DM channels arrive in no guild, so Ready catches up every DM
// that holds a cursor.
func TestCatchUp_ReadyFetchesDMCursors(t *testing.T) {
	r := newCatchUpRig(t, `[
		{"id":"201","channel_id":"600","content":"while down","timestamp":"2026-12-04T10:01:00Z","author":{"id":"u1","username":"alice"}}
	]`)
	if err := r.s.State.ChannelAdd(&discordgo.Channel{ID: "600", Type: discordgo.ChannelTypeDM}); err != nil {
		t.Fatal(err)
	}
	if err := r.b.cursors.Advance(t.Context(), "discord:dm/600", 200); err != nil {
		t.Fatal(err)
	}
	r.b.onReady(r.s, &discordgo.Ready{})
	delivered, fetches := r.snapshot()
	if strings.Join(delivered, ",") != "201" || len(fetches) != 1 || !strings.Contains(fetches[0], "after=200") {
		t.Fatalf("delivered = %v, fetches = %v", delivered, fetches)
	}
}

// A live message handled before its guild arrives moves the stored cursor past
// what was missed; the guild's first catch-up still starts at the boot cursor.
// A guild that comes back later, and one of a new session, start where the
// store stands then.
func TestCatchUp_LiveMessageBeforeGuildCreateDoesNotSkipMissed(t *testing.T) {
	r := newCatchUpRig(t, `[
		{"id":"102","channel_id":"500","content":"second","timestamp":"2026-12-04T10:02:00Z","author":{"id":"u1","username":"alice"}},
		{"id":"101","channel_id":"500","content":"first","timestamp":"2026-12-04T10:01:00Z","author":{"id":"u1","username":"alice"}}
	]`)
	if err := r.b.cursors.Advance(t.Context(), "discord:g1/500", 100); err != nil {
		t.Fatal(err)
	}
	r.b.snapshotCursors()
	r.b.onReady(r.s, &discordgo.Ready{SessionID: "s1"})
	r.b.onMessage(r.s, liveMessage("102"))

	r.b.onGuildCreate(r.s, guildCreate("102"))
	delivered, fetches := r.snapshot()
	if !slices.Contains(delivered, "101") || len(fetches) != 1 || !strings.Contains(fetches[0], "after=100") {
		t.Fatalf("delivered = %v, fetches = %v, want 101 from a page after 100", delivered, fetches)
	}

	r.b.onGuildCreate(r.s, guildCreate("103"))
	_, fetches = r.snapshot()
	if len(fetches) != 2 || !strings.Contains(fetches[1], "after=102") {
		t.Fatalf("guild came back: fetches = %v, want a page after 102", fetches)
	}

	if err := r.b.cursors.Advance(t.Context(), "discord:g1/500", 110); err != nil {
		t.Fatal(err)
	}
	r.b.onReady(r.s, &discordgo.Ready{SessionID: "s2"})
	r.b.onMessage(r.s, liveMessage("120"))
	r.b.onGuildCreate(r.s, guildCreate("120"))
	_, fetches = r.snapshot()
	if len(fetches) != 3 || !strings.Contains(fetches[2], "after=110") {
		t.Fatalf("new session: fetches = %v, want a page after 110", fetches)
	}
}

// Gateway handlers run concurrently, so an older id can be recorded after a
// newer one; the cursor keeps the newer.
func TestCursorNeverMovesBack(t *testing.T) {
	st := discstore.New(dyntest.Store(t, discstore.Entities...))
	for _, id := range []uint64{1300000000000000000, 1200000000000000000, 1400000000000000000, 9} {
		if err := st.Advance(t.Context(), "discord:g1/500", id); err != nil {
			t.Fatal(err)
		}
	}
	cursors, err := st.Cursors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := cursors["discord:g1/500"]; got != 1400000000000000000 {
		t.Fatalf("cursor = %d", got)
	}
}
