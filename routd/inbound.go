package routd

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kronael/arizuko/core"
	apiv1 "github.com/kronael/arizuko/routd/api/v1"
	"github.com/kronael/arizuko/store/chats"
	"github.com/kronael/arizuko/store/messages"
	"github.com/kronael/arizuko/store/routes"
)

// drainInbound appends the chat's accepted messages in the order routd
// received them. The caller holds the chat lock.
func (l *Loop) drainInbound(chatJID string) error {
	ctx := context.Background()
	rows, err := messages.InboundRows(ctx, l.db.Store, chatJID)
	if err != nil || len(rows) == 0 {
		return err
	}
	routes, err := routes.RouteTable(l.db.Store)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := l.appendInbound(ctx, row, routes); err != nil {
			return fmt.Errorf("append accepted message %s: %w", row.ID, err)
		}
	}
	return nil
}

func (l *Loop) appendInbound(ctx context.Context, row messages.InboundRow, routes []core.Route) error {
	var m apiv1.Message
	if err := json.Unmarshal([]byte(row.Body), &m); err != nil {
		return err
	}
	ts := row.ReceivedAt
	if m.Timestamp > 0 {
		ts = time.Unix(m.Timestamp, 0).UTC()
	}
	verb := m.Verb
	if verb == "" {
		verb = "message"
	}
	// The parent settles three things: a reply with no topic inherits the
	// parent's (BEFORE promotion, so the thread-participation check sees it),
	// except a Discord post, whose adapter always names its thread; the stored
	// parent names the sender, and the text where the adapter sent none; a reply
	// to a bot row is a mention.
	var parent core.Message
	hasParent := false
	if m.ReplyTo != "" {
		parent, hasParent = messages.MessageByID(l.db.Store, m.ChatJID, m.ReplyTo)
	}
	discordPost := core.JidPlatform(m.ChatJID) == "discord" &&
		(verb == "message" || verb == "mention")
	if m.Topic == "" && hasParent && !discordPost {
		m.Topic = parent.Topic
	}
	if hasParent {
		m.ReplyToSender = cmp.Or(parent.Name, parent.Sender)
		m.ReplyToText = cmp.Or(m.ReplyToText, parent.Content)
	}
	m.ReplyToText = truncate(m.ReplyToText, replyExcerptChars)
	// A message addresses the bot when the bot wrote it or it mentions the bot.
	// A reply to such a message, or any message in a thread rooted on one, is a
	// mention; a reaction is one only on the bot's own message.
	addressesBot := core.Message.AddressesBot
	directReply := hasParent &&
		(parent.BotMsg || verb == "message" && addressesBot(parent)) &&
		(verb != "message" || m.ReplyTo != m.Topic ||
			core.JidPlatform(m.ChatJID) != "slack")
	threadMention := false
	if verb != "untrusted" && verb != "mention" && !directReply && m.Topic != "" {
		stopped, err := chats.ThreadDisengaged(l.db.Store, m.ChatJID, m.Topic)
		if err != nil {
			return err
		}
		root, exists := messages.MessageByID(l.db.Store, m.ChatJID, m.Topic)
		threadMention = !stopped && exists && addressesBot(root)
	}
	if verb != "untrusted" && (directReply || threadMention) {
		verb = "mention"
	}
	// A ✅/❌ reaction on a held notice IS the verdict: rewrite it into the
	// command it stands for — one parser, one operator gate. HERE, not in steer,
	// which runs after route resolution: a reaction on a mention-only channel
	// never gets that far.
	if cmd := l.db.VerdictForReaction(m.ChatJID, m.ReplyTo, m.Content); cmd != "" {
		m.Content, verb = cmd, "mention"
	}
	message := buildMessageRow(m, ts, verb)
	// A held tool blocks the agent worker. Its verdict must not queue behind it.
	if l.handleVerdictCommand(m.ChatJID, message) {
		return messages.DropInbound(ctx, l.db.Store, row.ChatJID, row.ID)
	}
	// Engagement is NOT committed here: the folder is unknown until route
	// resolution. A claim with an empty folder would make Engaged return
	// ("", true) and misroute.
	return messages.AppendInbound(ctx, l.db.Store, message, m.IsGroup, routes)
}
