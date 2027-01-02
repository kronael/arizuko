package main

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/kronael/arizuko/chanlib"
	"github.com/kronael/arizuko/core"
	"github.com/kronael/arizuko/retry"
)

func TestSendHTTPFailureKinds(t *testing.T) {
	for _, tc := range []struct {
		code int
		kind string
	}{{400, "permanent"}, {408, "transient"}, {425, "transient"}} {
		err := &discordgo.RESTError{Response: &http.Response{StatusCode: tc.code, Status: http.StatusText(tc.code)}}
		got := retry.FromError(classifySendErr(err, ""), time.Now())
		if got.Kind != tc.kind {
			t.Errorf("status %d: %+v", tc.code, got)
		}
		if tc.code == http.StatusRequestTimeout && errors.Is(classifySendErr(err, ""), chanlib.ErrNotDelivered) {
			t.Errorf("status 408 proves no delivery")
		}
	}
}

func TestReplaceMentions(t *testing.T) {
	u := &discordgo.User{ID: "123456"}
	cases := []struct {
		name, in, assistant, want string
		user                      *discordgo.User
	}{
		{"standard", "hello <@123456> how are you", "Bot", "hello how are you", u},
		{"nick", "hey <@!123456> check this", "Bot", "hey check this", u},
		{"both formats", "<@99> and <@!99> twice", "Ari", "and twice", &discordgo.User{ID: "99"}},
		{"no match", "hello world no mentions", "Bot", "hello world no mentions", u},
		{"different user", "hello <@999999> other user", "Bot", "hello <@999999> other user", u},
		{"empty assistant name", "hello <@123456>", "", "hello", u},
		{"nil user", "hello <@123456>", "Bot", "hello <@123456>", nil},
		{"multiple", "<@42> said to <@42>: hi", "Agent", "said to: hi", &discordgo.User{ID: "42"}},
		// A bare ping must keep text: routd 400s on empty content.
		{"bare ping", "<@123456>", "Bot", "Bot", u},
		{"bare ping, no name", "<@123456>", "", "<@123456>", u},
	}
	for _, c := range cases {
		got := replaceMentions(c.in, c.assistant, c.user, nil)
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Every in-content user mention resolves to @Username via the message's
// Mentions list; the bot's own mention is dropped, and unresolved tokens stay
// verbatim.
func TestReplaceMentions_OtherUsers(t *testing.T) {
	self := &discordgo.User{ID: "1", Username: "botself"}
	mentions := []*discordgo.User{
		self,
		{ID: "2", Username: "alice"},
		{ID: "3", Username: "bob"},
	}
	cases := []struct{ name, in, want string }{
		{"other user", "thanks <@2>!", "thanks @alice!"},
		{"nick form", "ping <@!3> now", "ping @bob now"},
		{"bot mention dropped", "<@1> and <@2>", "and @alice"},
		{"unresolved stays", "who is <@999>?", "who is <@999>?"},
		{"mixed", "<@2> tell <@!3> and <@1>", "@alice tell @bob and"},
	}
	for _, c := range cases {
		if got := replaceMentions(c.in, "Ari", self, mentions); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestReplaceMentions_NoLeadingAtPrefix is the L158 regression: routd's prefix
// layer reads a LEADING `@name` as a delegation to the child group of that
// name, so a mention-triggered message must not start with one. The measured
// case is sloth's "<@bot> only on mentions", which produced 7 `@prefix: child
// group not found` warnings, one per poll.
func TestReplaceMentions_NoLeadingAtPrefix(t *testing.T) {
	self := &discordgo.User{ID: "77", Username: "sloth"}
	// Mirrors router.RePrefixAt.
	prefixAt := regexp.MustCompile(`^\s*@(\w[\w-]*)`)

	for _, in := range []string{
		"<@77> only on mentions",
		"<@!77> only on mentions",
		"  <@77> only on mentions",
		"<@77>",
	} {
		got := replaceMentions(in, "sloth", self, []*discordgo.User{self})
		if m := prefixAt.FindStringSubmatch(got); m != nil {
			t.Errorf("%q rewritten to %q: still parses as @prefix %q", in, got, m[1])
		}
		if strings.TrimSpace(got) == "" {
			t.Errorf("%q rewritten to empty content — routd 400s on that", in)
		}
	}
}

func TestARejectedTokenIsNamed(t *testing.T) {
	err := classifySendErr(&discordgo.RESTError{Response: &http.Response{StatusCode: 401, Status: "401 Unauthorized"}}, "")
	if !strings.Contains(err.Error(), "DISCORD_TOKEN") || !errors.Is(err, chanlib.ErrNotDelivered) {
		t.Fatalf("a 401 answers %v", err)
	}
}

func TestClassifySendErr(t *testing.T) {
	rl := &discordgo.RateLimitError{RateLimit: &discordgo.RateLimit{
		TooManyRequests: &discordgo.TooManyRequests{}, URL: "/channels/1/messages",
	}}
	refused := &discordgo.RESTError{
		Response:     &http.Response{StatusCode: 400, Status: "400 Bad Request"},
		ResponseBody: []byte(`{"code":50035,"message":"Invalid Form Body"}`),
	}
	upstream := &discordgo.RESTError{
		Response:     &http.Response{StatusCode: 500, Status: "500 Internal Server Error"},
		ResponseBody: []byte(`{"message":"Internal Server Error"}`),
	}
	cases := []struct {
		name    string
		err     error
		firstID string
		wantND  bool
		wantIR  bool
	}{
		{"rate limit before any chunk", rl, "", true, false},
		{"rate limit after a delivered chunk", rl, "17", false, false},
		{"transport error", errors.New("connection reset"), "", false, false},
		{"discord 400 refusal", refused, "", true, true},
		{"discord 400 after a chunk", refused, "17", false, true},
		{"discord 500 stays transient", upstream, "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := classifySendErr(c.err, c.firstID)
			if got == nil {
				t.Fatal("classifySendErr must always return an error")
			}
			if errors.Is(got, chanlib.ErrNotDelivered) != c.wantND {
				t.Fatalf("err = %v, ErrNotDelivered = %v, want %v", got, !c.wantND, c.wantND)
			}
			if errors.Is(got, chanlib.ErrInvalidRequest) != c.wantIR {
				t.Fatalf("err = %v, ErrInvalidRequest = %v, want %v", got, !c.wantIR, c.wantIR)
			}
			if c.wantIR && !strings.Contains(got.Error(), "Invalid Form Body") {
				t.Fatalf("err = %v, want Discord's reason in the text", got)
			}
		})
	}
}

// A reply names its parent's surface only when that is not its own.
func TestParentThread(t *testing.T) {
	const jid = "discord:g1/c1"
	for name, c := range map[string]struct {
		on   string
		ref  discordgo.MessageReference
		want string
	}{
		"same channel":          {"c1", discordgo.MessageReference{ChannelID: "c1", MessageID: "m"}, ""},
		"channel to thread":     {"c1", discordgo.MessageReference{ChannelID: "th7", MessageID: "m"}, "th7"},
		"thread to channel":     {"th7", discordgo.MessageReference{ChannelID: "c1", MessageID: "m"}, core.RootThread},
		"thread to its starter": {"th7", discordgo.MessageReference{ChannelID: "c1", MessageID: "th7"}, ""},
		"no channel":            {"c1", discordgo.MessageReference{MessageID: "m"}, ""},
		"forward":               {"c1", discordgo.MessageReference{Type: discordgo.MessageReferenceTypeForward, ChannelID: "c9", MessageID: "m"}, ""},
	} {
		if got := parentThread(&discordgo.Message{ChannelID: c.on, MessageReference: &c.ref}, jid); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Bot mode must request IntentsGuilds so Discord delivers GUILD_CREATE catch-up
// and THREAD_* state events for thread routing.
func TestNewBot_BotIntentsIncludeGuilds(t *testing.T) {
	b, err := newBot(config{DiscordToken: "test-token", UserMode: false})
	if err != nil {
		t.Fatalf("newBot: %v", err)
	}
	defer b.typing.Stop()

	intents := b.session.Identify.Intents
	for _, want := range []struct {
		name string
		bit  discordgo.Intent
	}{
		{"IntentsGuilds", discordgo.IntentsGuilds},
		{"IntentsGuildMessages", discordgo.IntentsGuildMessages},
		{"IntentMessageContent", discordgo.IntentMessageContent},
	} {
		if intents&want.bit == 0 {
			t.Errorf("bot intents %#x missing %s (%#x)", intents, want.name, want.bit)
		}
	}
}
